import React from 'react';
import {
  Activity,
  Copy,
  Gauge,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  Server,
  Zap,
} from 'lucide-react';
import { EdgeState, Node, Snapshot } from '../types';
import { formatBytes, formatTime, rttColor } from '../api';

interface Props {
  snapshot: Snapshot;
  selectedNode: Node | null;
  selectedEdge: EdgeState | null;
  probingNodeId: string | null;
  onProbeNode: (id: string) => void;
  onSpeedtestNode: (node: Node) => void;
  onCopy: (text: string, label: string) => void;
}

const Sparkline: React.FC<{ edge: EdgeState }> = ({ edge }) => {
  const samples = edge.samples.slice(-60);
  if (samples.length < 2) {
    return (
      <div style={{ padding: 14, textAlign: 'center', color: '#64748b', fontSize: 11 }}>
        等待更多探测采样点...
      </div>
    );
  }
  const W = 310;
  const H = 96;
  const pad = 10;
  const maxRtt = Math.max(10, ...samples.map((s) => s.rttMs || 0)) * 1.15;
  const pts = samples
    .map((s, i) => {
      const x = pad + (i / (samples.length - 1)) * (W - pad * 2);
      const y = H - pad - ((s.mode === 'offline' ? maxRtt : s.rttMs) / maxRtt) * (H - pad * 2);
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
  const color = rttColor(edge.rttMs, edge.mode, edge.lossPct);

  return (
    <svg width="100%" viewBox={`0 0 ${W} ${H}`} style={{ display: 'block', background: 'rgba(6, 10, 18, 0.7)', borderRadius: 8, border: '1px solid rgba(148,163,184,0.12)' }}>
      {/* Loss bars */}
      {samples.map((s, i) => {
        if (s.lossPct <= 0) return null;
        const x = pad + (i / (samples.length - 1)) * (W - pad * 2);
        const bh = Math.min(H - pad * 2, (s.lossPct / 100) * (H - pad * 2));
        return (
          <rect key={i} x={x - 1.5} y={H - pad - bh} width={3} height={bh} fill="rgba(244,63,94,0.48)" />
        );
      })}
      <polyline fill="none" stroke={color} strokeWidth={2} strokeLinejoin="round" points={pts} />
      <text x={pad} y={14} fontSize={9.5} fill="#64748b" className="mono">
        Max {maxRtt.toFixed(0)}ms
      </text>
      <text x={W - pad} y={H - 3} fontSize={9.5} fill="#64748b" textAnchor="end" className="mono">
        近 {samples.length} 次采样
      </text>
    </svg>
  );
};

export const NodeEdgeInspector: React.FC<Props> = ({
  snapshot,
  selectedNode,
  selectedEdge,
  probingNodeId,
  onProbeNode,
  onSpeedtestNode,
  onCopy,
}) => {
  const nodeMap = new Map(snapshot.nodes.map((n) => [n.id, n]));

  // Prefer explicit edge view when selectedEdge exists and no node override or user clicked an edge.
  if (selectedEdge) {
    const src = nodeMap.get(selectedEdge.srcId);
    const dst = nodeMap.get(selectedEdge.dstId);
    const color = rttColor(selectedEdge.rttMs, selectedEdge.mode, selectedEdge.lossPct);
    const relatedEvents = snapshot.events
      .filter((ev) => ev.srcId === selectedEdge.srcId && ev.dstId === selectedEdge.dstId)
      .slice(0, 6);

    return (
      <div className="card inspector">
        <div className="card-header">
          <div className="card-title">
            <Activity size={14} color={color} />
            链路详情
          </div>
          <span
            className={`pill ${selectedEdge.mode === 'derp' ? 'derp' : selectedEdge.mode === 'direct' ? 'live' : ''}`}
          >
            {selectedEdge.mode === 'direct'
              ? '直连 Direct'
              : selectedEdge.mode === 'derp'
                ? `中继 DERP(${(selectedEdge.derpRegion || '').toUpperCase()})`
                : selectedEdge.mode === 'estimated'
                  ? 'DERP 估算值'
                  : '离线 Offline'}
          </span>
        </div>
        <div className="inspector-body">
          <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
            <div style={{ fontSize: 13, fontWeight: 700 }}>
              {src?.displayName || selectedEdge.srcId} → {dst?.displayName || selectedEdge.dstId}
            </div>
            <div className="mono" style={{ fontSize: 11, color: '#94a3b8' }}>
              {selectedEdge.endpoint || (selectedEdge.derpName ? `经由 ${selectedEdge.derpName}` : '等待Endpoint探测')}
            </div>
            {selectedEdge.upgradedFromDerp && (
              <span className="pill live" style={{ alignSelf: 'flex-start', marginTop: 4 }}>
                <Sparkles size={11} /> 已从 DERP 打洞升级为直连
              </span>
            )}
            <div style={{ fontSize: 10.5, color: '#64748b' }}>
              数据来源：
              {selectedEdge.provenance === 'live'
                ? 'LIVE 实测'
                : selectedEdge.provenance === 'sim'
                  ? 'DEMO 仿真'
                  : 'DERP-EST 估算（可在矩阵页发起 SSH 只读网格探测实测）'}
              {' · '}
              {formatTime(selectedEdge.lastUpdated)}
            </div>
          </div>

          <div className="stat-grid">
            <div className="stat-box">
              <div className="stat-box-label">当前 RTT</div>
              <div className="stat-box-val mono" style={{ color }}>
                {selectedEdge.mode === 'offline' ? '—' : `${selectedEdge.rttMs.toFixed(2)} ms`}
              </div>
            </div>
            <div className="stat-box">
              <div className="stat-box-label">丢包率</div>
              <div
                className="stat-box-val mono"
                style={{ color: selectedEdge.lossPct >= 5 ? '#f43f5e' : '#10b981' }}
              >
                {selectedEdge.lossPct.toFixed(1)}%
              </div>
            </div>
            <div className="stat-box">
              <div className="stat-box-label">均值 / P95</div>
              <div className="stat-box-val mono">
                {selectedEdge.avgRttMs.toFixed(1)} / {selectedEdge.p95RttMs.toFixed(1)}
              </div>
            </div>
            <div className="stat-box">
              <div className="stat-box-label">Min / Max / 抖动</div>
              <div className="stat-box-val mono" style={{ fontSize: 12 }}>
                {selectedEdge.minRttMs.toFixed(1)} / {selectedEdge.maxRttMs.toFixed(1)} / {selectedEdge.jitterMs.toFixed(1)}
              </div>
            </div>
          </div>

          <div>
            <div className="form-label" style={{ marginBottom: 6 }}>
              RTT & 丢包走势（红柱为丢包）
            </div>
            <Sparkline edge={selectedEdge} />
          </div>

          {dst && !dst.isSelf && selectedEdge.srcId === snapshot.selfId && (
            <div style={{ display: 'flex', gap: 8 }}>
              <button
                className="btn primary"
                style={{ flex: 1, justifyContent: 'center' }}
                disabled={!dst.online || probingNodeId === dst.id}
                onClick={() => onProbeNode(dst.id)}
              >
                <RefreshCw size={13} className={probingNodeId === dst.id ? 'spin' : undefined} />
                {probingNodeId === dst.id ? '探测中...' : '深度探测'}
              </button>
              <button
                className="btn"
                style={{ flex: 1, justifyContent: 'center' }}
                disabled={!dst.online}
                onClick={() => onSpeedtestNode(dst)}
              >
                <Gauge size={13} />
                带宽测速
              </button>
            </div>
          )}

          {relatedEvents.length > 0 && (
            <div>
              <div className="form-label" style={{ marginBottom: 5 }}>
                该链路近期事件
              </div>
              <div style={{ display: 'flex', flexDirection: 'column', gap: 5 }}>
                {relatedEvents.map((ev) => (
                  <div key={ev.id} className={`event-item ${ev.severity}`} style={{ fontSize: 11 }}>
                    <span className="mono" style={{ color: '#64748b' }}>
                      {formatTime(ev.timestamp)}
                    </span>
                    <span>{ev.message}</span>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      </div>
    );
  }

  if (selectedNode) {
    const edgeFromSelf = !selectedNode.isSelf
      ? snapshot.edges.find((e) => e.srcId === snapshot.selfId && e.dstId === selectedNode.id)
      : undefined;

    return (
      <div className="card inspector">
        <div className="card-header">
          <div className="card-title">
            <Server size={14} color={selectedNode.online ? '#10b981' : '#64748b'} />
            节点详情
          </div>
          <span className={`pill ${selectedNode.online ? 'live' : ''}`}>
            {selectedNode.online ? '在线 Online' : '离线 Offline'}
          </span>
        </div>
        <div className="inspector-body">
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
              <span style={{ fontSize: 15, fontWeight: 700 }}>{selectedNode.displayName}</span>
              {selectedNode.isProduction && (
                <span className="pill prod">
                  <ShieldAlert size={11} /> 生产节点
                </span>
              )}
            </div>
            <div style={{ fontSize: 11.5, color: '#94a3b8', marginTop: 2 }}>{selectedNode.roleLabel}</div>
          </div>

          <div className="stat-grid">
            <div className="stat-box" style={{ gridColumn: '1 / -1' }}>
              <div className="stat-box-label">Tailscale IPv4</div>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginTop: 2 }}>
                <span className="mono" style={{ fontSize: 14, fontWeight: 700 }}>
                  {selectedNode.tailscaleIP || '—'}
                </span>
                <button
                  className="btn sm"
                  onClick={() => onCopy(selectedNode.tailscaleIP, 'Tailscale IP')}
                >
                  <Copy size={11} /> 复制
                </button>
              </div>
            </div>

            {selectedNode.dnsName && (
              <div className="stat-box" style={{ gridColumn: '1 / -1' }}>
                <div className="stat-box-label">MagicDNS</div>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginTop: 2, gap: 6 }}>
                  <span className="mono" style={{ fontSize: 11.5, wordBreak: 'break-all' }}>
                    {selectedNode.dnsName}
                  </span>
                  <button className="btn sm" onClick={() => onCopy(selectedNode.dnsName, 'MagicDNS')}>
                    <Copy size={11} />
                  </button>
                </div>
              </div>
            )}

            <div className="stat-box">
              <div className="stat-box-label">Home DERP</div>
              <div className="stat-box-val mono" style={{ fontSize: 12 }}>
                {selectedNode.homeDerp ? selectedNode.homeDerp.toUpperCase() : '—'}
                {selectedNode.homeDerpName ? (
                  <span style={{ color: '#64748b', fontWeight: 400 }}> · {selectedNode.homeDerpName}</span>
                ) : null}
              </div>
            </div>
            <div className="stat-box">
              <div className="stat-box-label">操作系统 / SSH 别名</div>
              <div className="stat-box-val mono" style={{ fontSize: 12 }}>
                {selectedNode.os} / {selectedNode.sshAlias || '—'}
              </div>
            </div>
            <div className="stat-box">
              <div className="stat-box-label">累计接收 Rx</div>
              <div className="stat-box-val mono" style={{ fontSize: 13 }}>
                {formatBytes(selectedNode.rxBytes)}
              </div>
            </div>
            <div className="stat-box">
              <div className="stat-box-label">累计发送 Tx</div>
              <div className="stat-box-val mono" style={{ fontSize: 13 }}>
                {formatBytes(selectedNode.txBytes)}
              </div>
            </div>
          </div>

          {edgeFromSelf && (
            <div>
              <div className="form-label" style={{ marginBottom: 6 }}>
                本机 → 该节点实时曲线（{edgeFromSelf.mode === 'direct' ? '直连' : edgeFromSelf.mode === 'derp' ? `DERP ${(edgeFromSelf.derpRegion || '').toUpperCase()}` : '离线'}）
              </div>
              <Sparkline edge={edgeFromSelf} />
            </div>
          )}

          {!selectedNode.isSelf && (
            <div style={{ display: 'flex', gap: 8 }}>
              <button
                className="btn primary"
                style={{ flex: 1, justifyContent: 'center' }}
                disabled={!selectedNode.online || probingNodeId === selectedNode.id}
                onClick={() => onProbeNode(selectedNode.id)}
              >
                <Zap size={13} />
                {probingNodeId === selectedNode.id ? '深度探测中...' : '深度探测'}
              </button>
              <button
                className="btn"
                style={{ flex: 1, justifyContent: 'center' }}
                disabled={!selectedNode.online}
                onClick={() => onSpeedtestNode(selectedNode)}
              >
                <Gauge size={13} />
                测速
              </button>
            </div>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="card inspector">
      <div className="card-header">
        <div className="card-title">节点与链路检查器</div>
      </div>
      <div className="inspector-body" style={{ justifyContent: 'center', alignItems: 'center', color: '#64748b', textAlign: 'center' }}>
        <Activity size={28} style={{ opacity: 0.35 }} />
        <div>点击左侧拓扑图中的任意节点或连线，查看直连 Endpoint、DERP 中继详情与实时延迟走势。</div>
      </div>
    </div>
  );
};
