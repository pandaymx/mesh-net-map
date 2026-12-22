import React, { useMemo, useState } from 'react';
import { Activity, Globe2, RefreshCw, AlertCircle, Sparkles } from 'lucide-react';
import { Snapshot } from '../types';
import { formatTime } from '../api';

interface Props {
  snapshot: Snapshot;
  netcheckBusy: boolean;
  onRunNetcheck: () => void;
}

const SERIES_COLORS = [
  '#10b981',
  '#06b6d4',
  '#a855f7',
  '#f59e0b',
  '#3b82f6',
  '#f43f5e',
  '#84cc16',
  '#ec4899',
];

export const TrendsAndDerp: React.FC<Props> = ({
  snapshot,
  netcheckBusy,
  onRunNetcheck,
}) => {
  const [chartMetric, setChartMetric] = useState<'rtt' | 'loss'>('rtt');
  const [hiddenNodes, setHiddenNodes] = useState<string[]>([]);
  const [severityFilter, setSeverityFilter] = useState<'all' | 'warn' | 'critical'>('all');

  const peerEdges = useMemo(() => {
    return snapshot.edges
      .filter((e) => e.srcId === snapshot.selfId && e.samples.length > 0)
      .filter((e) => {
        const n = snapshot.nodes.find((x) => x.id === e.dstId);
        return n && n.online;
      });
  }, [snapshot.edges, snapshot.selfId, snapshot.nodes]);

  const toggleNode = (dstId: string) => {
    setHiddenNodes((prev) =>
      prev.includes(dstId) ? prev.filter((x) => x !== dstId) : [...prev, dstId]
    );
  };

  const activeSeries = peerEdges.filter((e) => !hiddenNodes.includes(e.dstId));
  const W = 740;
  const H = 260;
  const padL = 44;
  const padR = 16;
  const padT = 18;
  const padB = 28;

  const { maxVal, minTs, maxTs } = useMemo(() => {
    let maxV = chartMetric === 'loss' ? 20 : 40;
    let mn = Infinity;
    let mx = -Infinity;
    for (const e of activeSeries) {
      for (const s of e.samples) {
        const val = chartMetric === 'loss' ? s.lossPct : s.rttMs;
        if (s.mode !== 'offline' && val > maxV) maxV = val;
        if (s.timestamp < mn) mn = s.timestamp;
        if (s.timestamp > mx) mx = s.timestamp;
      }
    }
    if (!Number.isFinite(mn)) {
      mn = Date.now() - 60000;
      mx = Date.now();
    }
    return { maxVal: maxV * 1.12, minTs: mn, maxTs: Math.max(mn + 1000, mx) };
  }, [activeSeries, chartMetric]);

  const filteredEvents = useMemo(() => {
    return snapshot.events.filter((ev) => {
      if (severityFilter === 'all') return true;
      if (severityFilter === 'warn') return ev.severity === 'warn' || ev.severity === 'critical';
      return ev.severity === 'critical';
    });
  }, [snapshot.events, severityFilter]);

  const nc = snapshot.netcheck;
  const maxDerpLat = useMemo(() => {
    if (!nc || !nc.regions.length) return 300;
    return Math.max(100, ...nc.regions.map((r) => (r.latencyMs > 0 ? r.latencyMs : 0)));
  }, [nc]);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="two-col">
        {/* Multi-node trend chart */}
        <div className="card">
          <div className="card-header">
            <div className="card-title">
              <Activity size={15} color="#10b981" />
              多节点实时 {chartMetric === 'rtt' ? 'RTT 延迟' : '丢包率'} 走势
            </div>
            <div className="tabs" style={{ padding: 2 }}>
              <button
                className={`tab-btn ${chartMetric === 'rtt' ? 'active' : ''}`}
                style={{ padding: '4px 9px', fontSize: 11 }}
                onClick={() => setChartMetric('rtt')}
              >
                RTT (ms)
              </button>
              <button
                className={`tab-btn ${chartMetric === 'loss' ? 'active' : ''}`}
                style={{ padding: '4px 9px', fontSize: 11 }}
                onClick={() => setChartMetric('loss')}
              >
                丢包 (%)
              </button>
            </div>
          </div>
          <div className="card-body">
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 10 }}>
              {peerEdges.map((e, i) => {
                const node = snapshot.nodes.find((n) => n.id === e.dstId);
                const color = SERIES_COLORS[i % SERIES_COLORS.length];
                const hidden = hiddenNodes.includes(e.dstId);
                return (
                  <button
                    key={e.key}
                    className="btn sm"
                    onClick={() => toggleNode(e.dstId)}
                    style={{
                      opacity: hidden ? 0.35 : 1,
                      borderColor: hidden ? undefined : `${color}80`,
                    }}
                  >
                    <span
                      style={{
                        width: 8,
                        height: 8,
                        borderRadius: '50%',
                        background: color,
                        display: 'inline-block',
                      }}
                    />
                    {node?.displayName || e.dstId}
                    <span className="mono" style={{ color: '#94a3b8' }}>
                      {chartMetric === 'rtt' ? `${e.rttMs.toFixed(1)}ms` : `${e.lossPct.toFixed(1)}%`}
                    </span>
                  </button>
                );
              })}
            </div>

            <svg width="100%" viewBox={`0 0 ${W} ${H}`} style={{ display: 'block', background: '#060a12', borderRadius: 10, border: '1px solid rgba(148,163,184,0.12)' }}>
              {/* Grid lines */}
              {[0, 0.25, 0.5, 0.75, 1].map((frac) => {
                const y = padT + (1 - frac) * (H - padT - padB);
                const val = maxVal * frac;
                return (
                  <g key={frac}>
                    <line x1={padL} y1={y} x2={W - padR} y2={y} stroke="rgba(148,163,184,0.1)" strokeDasharray="3 4" />
                    <text x={padL - 6} y={y + 3} fontSize={9.5} fill="#64748b" textAnchor="end" className="mono">
                      {val.toFixed(0)}
                    </text>
                  </g>
                );
              })}

              {/* SLA reference lines in RTT mode */}
              {chartMetric === 'rtt' &&
                [20, 80].map((sla) => {
                  if (sla > maxVal) return null;
                  const y = padT + (1 - sla / maxVal) * (H - padT - padB);
                  return (
                    <g key={sla}>
                      <line
                        x1={padL}
                        y1={y}
                        x2={W - padR}
                        y2={y}
                        stroke={sla === 20 ? 'rgba(16,185,129,0.4)' : 'rgba(245,158,11,0.45)'}
                        strokeDasharray="6 4"
                      />
                      <text x={W - padR - 4} y={y - 3} fontSize={9} fill={sla === 20 ? '#10b981' : '#f59e0b'} textAnchor="end" className="mono">
                        SLA {sla}ms
                      </text>
                    </g>
                  );
                })}

              {/* Series polylines */}
              {activeSeries.map((e) => {
                const colorIdx = peerEdges.findIndex((p) => p.key === e.key);
                const color = SERIES_COLORS[Math.max(0, colorIdx) % SERIES_COLORS.length];
                const pts = e.samples
                  .filter((s) => s.mode !== 'offline')
                  .map((s) => {
                    const x = padL + ((s.timestamp - minTs) / (maxTs - minTs)) * (W - padL - padR);
                    const val = chartMetric === 'loss' ? s.lossPct : s.rttMs;
                    const y = padT + (1 - Math.min(maxVal, val) / maxVal) * (H - padT - padB);
                    return `${x.toFixed(1)},${y.toFixed(1)}`;
                  })
                  .join(' ');
                if (!pts) return null;
                return (
                  <polyline
                    key={e.key}
                    fill="none"
                    stroke={color}
                    strokeWidth={2}
                    strokeLinejoin="round"
                    points={pts}
                  />
                );
              })}

              <text x={padL} y={H - 8} fontSize={9.5} fill="#64748b" className="mono">
                {formatTime(minTs)}
              </text>
              <text x={W - padR} y={H - 8} fontSize={9.5} fill="#64748b" textAnchor="end" className="mono">
                {formatTime(maxTs)}
              </text>
            </svg>
          </div>
        </div>

        {/* DERP Leaderboard */}
        <div className="card">
          <div className="card-header">
            <div className="card-title">
              <Globe2 size={15} color="#a855f7" />
              DERP 中继延迟排行 (Netcheck)
            </div>
            <button className="btn sm" disabled={netcheckBusy} onClick={onRunNetcheck}>
              <RefreshCw size={12} />
              {netcheckBusy ? '检测中...' : '重新 Netcheck'}
            </button>
          </div>
          <div className="card-body">
            {nc ? (
              <>
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 12 }}>
                  <span className={`pill ${nc.udp ? 'live' : 'prod'}`}>UDP: {nc.udp ? '支持' : '受限'}</span>
                  <span className={`pill ${nc.ipv6 ? 'live' : ''}`}>IPv6: {nc.ipv6 ? '可用' : '不可用'}</span>
                  <span className={`pill ${nc.ipv4 ? 'live' : ''}`}>IPv4: {nc.ipv4 ? '可用' : '受限'}</span>
                  <span className={`pill ${nc.mappingVariesByDestIP ? 'demo' : 'live'}`}>
                    NAT: {nc.mappingVariesByDestIP == null ? '未知' : nc.mappingVariesByDestIP ? 'Symmetric 对称型' : 'Cone 易打洞'}
                  </span>
                  <span className="pill derp">
                    首选: {(nc.preferredDerpCode || '-').toUpperCase()}
                  </span>
                </div>
                <div style={{ maxHeight: 245, overflowY: 'auto', paddingRight: 4 }}>
                  {nc.regions.slice(0, 16).map((rg) => {
                    const pct = rg.latencyMs > 0 ? Math.min(100, (rg.latencyMs / maxDerpLat) * 100) : 0;
                    const barColor = rg.preferred
                      ? '#10b981'
                      : rg.latencyMs < 200
                        ? '#06b6d4'
                        : rg.latencyMs < 260
                          ? '#f59e0b'
                          : '#a855f7';
                    return (
                      <div key={rg.id} className="derp-row">
                        <span className="mono" style={{ fontSize: 11, fontWeight: 700, color: rg.preferred ? '#10b981' : '#e2e8f0' }}>
                          {rg.code.toUpperCase()}
                          {rg.preferred ? ' ★' : ''}
                        </span>
                        <span style={{ fontSize: 11.5, color: '#94a3b8', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {rg.name}
                        </span>
                        <div className="derp-bar-bg">
                          <div className="derp-bar-fill" style={{ width: `${pct}%`, background: barColor }} />
                        </div>
                        <span className="mono" style={{ fontSize: 11, textAlign: 'right', color: barColor }}>
                          {rg.latencyMs > 0 ? `${rg.latencyMs.toFixed(1)}ms` : 'N/A'}
                        </span>
                      </div>
                    );
                  })}
                </div>
              </>
            ) : (
              <div style={{ color: '#64748b', padding: 24, textAlign: 'center' }}>
                正在等待首次 Netcheck 结果...
              </div>
            )}
          </div>
        </div>
      </div>

      {/* Anomaly & Path-Switch Timeline */}
      <div className="card">
        <div className="card-header">
          <div className="card-title">
            <AlertCircle size={15} color="#f59e0b" />
            路径切换 & 异常事件时间线
            <span className="pill">{filteredEvents.length}</span>
          </div>
          <div className="tabs" style={{ padding: 2 }}>
            {(
              [
                ['all', '全部'],
                ['warn', '警告及以上'],
                ['critical', '严重'],
              ] as const
            ).map(([k, label]) => (
              <button
                key={k}
                className={`tab-btn ${severityFilter === k ? 'active' : ''}`}
                style={{ padding: '4px 9px', fontSize: 11 }}
                onClick={() => setSeverityFilter(k)}
              >
                {label}
              </button>
            ))}
          </div>
        </div>
        <div className="card-body">
          {filteredEvents.length === 0 ? (
            <div style={{ color: '#64748b', textAlign: 'center', padding: 20 }}>
              暂无匹配事件，当前私有网络链路运行平稳。
            </div>
          ) : (
            <div className="event-list">
              {filteredEvents.map((ev) => (
                <div key={ev.id} className={`event-item ${ev.severity}`}>
                  <span className="mono" style={{ color: '#64748b', fontSize: 11, minWidth: 64 }}>
                    {formatTime(ev.timestamp)}
                  </span>
                  <span
                    className={`pill ${ev.severity === 'critical' ? 'prod' : ev.severity === 'warn' ? 'demo' : 'live'}`}
                    style={{ fontSize: 10 }}
                  >
                    {ev.type === 'path_upgrade' && <Sparkles size={10} />}
                    {ev.type}
                  </span>
                  <span style={{ flex: 1 }}>{ev.message}</span>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
