import React, { useEffect, useMemo, useState } from 'react';
import { Gauge, Play, Square, Trash2, AlertTriangle, ShieldAlert } from 'lucide-react';
import { Node, Snapshot, SpeedtestProgress } from '../types';
import { formatTime } from '../api';

interface Props {
  snapshot: Snapshot;
  activeProgress: SpeedtestProgress | null;
  preselectedTargetId: string | null;
  onStart: (payload: {
    targetId?: string;
    targetName?: string;
    targetIP?: string;
    engine: string;
    direction: string;
    sizeMb: number;
    agentPort?: number;
    httpUrl?: string;
    confirmProd?: boolean;
  }) => Promise<void>;
  onCancel: (id: string) => void;
  onDelete: (id: string) => void;
}

const GaugeSvg: React.FC<{ mbps: number; label: string; phase: string }> = ({ mbps, label, phase }) => {
  const maxScale = Math.max(100, mbps * 1.25);
  const pct = Math.min(1, mbps / maxScale);
  const r = 74;
  const cx = 110;
  const cy = 96;
  const startAngle = Math.PI;
  const endAngle = Math.PI + Math.PI * pct;
  const arc = (sa: number, ea: number) => {
    const x1 = cx + r * Math.cos(sa);
    const y1 = cy + r * Math.sin(sa);
    const x2 = cx + r * Math.cos(ea);
    const y2 = cy + r * Math.sin(ea);
    return `M ${x1} ${y1} A ${r} ${r} 0 0 1 ${x2} ${y2}`;
  };
  const stroke = phase === 'upload' ? '#a855f7' : '#10b981';

  return (
    <svg width="220" height="122" viewBox="0 0 220 122">
      <path d={arc(Math.PI, Math.PI * 2)} fill="none" stroke="rgba(148,163,184,0.16)" strokeWidth={13} strokeLinecap="round" />
      {pct > 0 && (
        <path d={arc(startAngle, endAngle)} fill="none" stroke={stroke} strokeWidth={13} strokeLinecap="round" />
      )}
      <text x={cx} y={cy - 10} textAnchor="middle" fontSize={28} fontWeight={800} fill="#f8fafc" className="mono">
        {mbps >= 1000 ? `${(mbps / 1000).toFixed(2)}` : mbps.toFixed(mbps >= 100 ? 0 : 1)}
      </text>
      <text x={cx} y={cy + 10} textAnchor="middle" fontSize={11} fill="#94a3b8" className="mono">
        {mbps >= 1000 ? 'Gbps' : 'Mbps'} · {label}
      </text>
    </svg>
  );
};

export const SpeedtestPanel: React.FC<Props> = ({
  snapshot,
  activeProgress,
  preselectedTargetId,
  onStart,
  onCancel,
  onDelete,
}) => {
  const onlinePeers = useMemo(
    () => snapshot.nodes.filter((n) => !n.isSelf && n.online),
    [snapshot.nodes]
  );

  const [engine, setEngine] = useState<'loopback' | 'agent_http' | 'ssh_pipe' | 'http_url'>('loopback');
  const [targetId, setTargetId] = useState<string>('');
  const [direction, setDirection] = useState<'both' | 'download' | 'upload'>('both');
  const [sizeMb, setSizeMb] = useState<number>(8);
  const [agentPort, setAgentPort] = useState<number>(4310);
  const [httpUrl, setHttpUrl] = useState<string>('http://127.0.0.1:4310/api/speedtest/stream?bytes=8388608');
  const [showProdConfirm, setShowProdConfirm] = useState(false);

  useEffect(() => {
    if (preselectedTargetId) {
      setTargetId(preselectedTargetId);
      setEngine('agent_http');
    } else if (!targetId && onlinePeers.length > 0) {
      setTargetId(onlinePeers[0].id);
    }
  }, [preselectedTargetId, onlinePeers, targetId]);

  const targetNode: Node | undefined = snapshot.nodes.find((n) => n.id === targetId);
  const isRunning = activeProgress != null && activeProgress.status === 'running';

  const latest = !isRunning && snapshot.speedtests.length > 0 ? snapshot.speedtests[0] : null;
  const shownSamples = isRunning ? activeProgress.samples : latest?.samples || [];
  const gaugeVal = isRunning
    ? activeProgress.currentMbps
    : latest
      ? Math.max(latest.downloadMbps, latest.uploadMbps)
      : 0;
  const gaugeLabel = isRunning
    ? activeProgress.phase === 'upload'
      ? '实时上行'
      : '实时下行'
    : latest
      ? `最近峰值`
      : '待机中';
  const idleRtt = isRunning ? activeProgress.idleRttMs : latest?.idleRttMs || 0;
  const loadedRtt = isRunning ? activeProgress.loadedRttMs : latest?.loadedRttMs || 0;
  const bloat = isRunning ? activeProgress.bufferbloatMs : latest?.bufferbloatMs || 0;

  const submitTest = async (confirmProd = false) => {
    if (engine === 'ssh_pipe' && targetNode?.isProduction && !confirmProd) {
      setShowProdConfirm(true);
      return;
    }
    setShowProdConfirm(false);
    await onStart({
      targetId: engine === 'loopback' ? undefined : targetNode?.id,
      targetName: engine === 'loopback' ? '本机回环自测' : targetNode?.displayName,
      targetIP: engine === 'loopback' ? '127.0.0.1' : targetNode?.tailscaleIP,
      engine,
      direction,
      sizeMb,
      agentPort,
      httpUrl,
      confirmProd,
    });
  };

  // Waveform SVG points
  const W = 680;
  const H = 170;
  const maxMbps = Math.max(50, ...shownSamples.map((s) => Math.max(s.downloadMbps || 0, s.uploadMbps || 0))) * 1.15;
  const maxT = Math.max(1, ...shownSamples.map((s) => s.elapsedSec || 0));
  const dlPts = shownSamples
    .filter((s) => s.downloadMbps > 0)
    .map((s) => `${(32 + (s.elapsedSec / maxT) * (W - 48)).toFixed(1)},${(H - 24 - (s.downloadMbps / maxMbps) * (H - 40)).toFixed(1)}`)
    .join(' ');
  const ulPts = shownSamples
    .filter((s) => s.uploadMbps > 0)
    .map((s) => `${(32 + (s.elapsedSec / maxT) * (W - 48)).toFixed(1)},${(H - 24 - (s.uploadMbps / maxMbps) * (H - 40)).toFixed(1)}`)
    .join(' ');

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="speed-grid">
        {/* Control Panel */}
        <div className="card">
          <div className="card-header">
            <div className="card-title">
              <Gauge size={15} color="#10b981" />
              测速控制台
            </div>
          </div>
          <div className="card-body">
            <div className="form-field">
              <label className="form-label">测速引擎</label>
              <select value={engine} onChange={(e) => setEngine(e.target.value as any)}>
                <option value="loopback">本机回环自测（Loopback 零依赖）</option>
                <option value="agent_http">对端 Agent HTTP 流（需目标运行 --agent）</option>
                <option value="ssh_pipe">SSH 只读内存管道（免装软件 / 零写盘）</option>
                <option value="http_url">自定义 HTTP Endpoint（仅下行）</option>
              </select>
            </div>

            {engine !== 'loopback' && engine !== 'http_url' && (
              <div className="form-field">
                <label className="form-label">目标节点</label>
                <select value={targetId} onChange={(e) => setTargetId(e.target.value)}>
                  {onlinePeers.map((n) => (
                    <option key={n.id} value={n.id}>
                      {n.displayName} ({n.tailscaleIP}){n.isProduction ? ' [PROD]' : ''}
                    </option>
                  ))}
                </select>
              </div>
            )}

            {engine === 'agent_http' && (
              <div className="form-field">
                <label className="form-label">对端 Agent 端口</label>
                <input
                  type="number"
                  value={agentPort}
                  onChange={(e) => setAgentPort(Number(e.target.value) || 4310)}
                />
              </div>
            )}

            {engine === 'http_url' && (
              <div className="form-field">
                <label className="form-label">HTTP 下载地址</label>
                <input type="text" value={httpUrl} onChange={(e) => setHttpUrl(e.target.value)} />
              </div>
            )}

            <div className="form-field">
              <label className="form-label">测试方向</label>
              <div className="tabs" style={{ width: '100%' }}>
                {(
                  [
                    ['both', '双向'],
                    ['download', '仅下行'],
                    ['upload', '仅上行'],
                  ] as const
                ).map(([k, label]) => (
                  <button
                    key={k}
                    className={`tab-btn ${direction === k ? 'active' : ''}`}
                    style={{ flex: 1, justifyContent: 'center', fontSize: 11 }}
                    disabled={engine === 'http_url' && k !== 'download'}
                    onClick={() => setDirection(k)}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            <div className="form-field">
              <label className="form-label">传输数据量</label>
              <div className="tabs" style={{ width: '100%' }}>
                {[4, 8, 16, 32].map((sz) => (
                  <button
                    key={sz}
                    className={`tab-btn ${sizeMb === sz ? 'active' : ''}`}
                    style={{ flex: 1, justifyContent: 'center', fontSize: 11 }}
                    onClick={() => setSizeMb(sz)}
                  >
                    {sz}MB
                  </button>
                ))}
              </div>
            </div>

            {engine === 'agent_http' && (
              <div style={{ fontSize: 11, color: '#94a3b8', background: 'rgba(6,182,212,0.08)', border: '1px solid rgba(6,182,212,0.25)', padding: '8px 10px', borderRadius: 8, marginBottom: 12 }}>
                对端启动命令：<br />
                <code className="mono" style={{ color: '#67e8f9' }}>./mesh-net-map --agent --addr 0.0.0.0:{agentPort}</code>
              </div>
            )}

            {isRunning ? (
              <button
                className="btn danger"
                style={{ width: '100%', justifyContent: 'center', padding: '9px 14px' }}
                onClick={() => onCancel(activeProgress.id)}
              >
                <Square size={13} /> 停止测速 ({activeProgress.progressPct.toFixed(0)}%)
              </button>
            ) : (
              <button
                className="btn primary"
                style={{ width: '100%', justifyContent: 'center', padding: '9px 14px' }}
                onClick={() => submitTest(false)}
              >
                <Play size={13} /> 开始带宽测速
              </button>
            )}
          </div>
        </div>

        {/* Live Telemetry Gauge & Waveform */}
        <div className="card">
          <div className="card-header">
            <div className="card-title">
              实时吞吐波形与满载 Bufferbloat
              {isRunning && <span className="pill live"><span className="dot-pulse" /> {activeProgress.phase.toUpperCase()}</span>}
            </div>
            {latest && !isRunning && (
              <span className={`pill ${latest.status === 'completed' ? 'live' : 'prod'}`}>
                上次：{latest.targetName} ({latest.status})
              </span>
            )}
          </div>
          <div className="card-body">
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 16, alignItems: 'center', justifyContent: 'space-between', marginBottom: 12 }}>
              <GaugeSvg
                mbps={gaugeVal}
                label={gaugeLabel}
                phase={isRunning ? activeProgress.phase : 'download'}
              />
              <div className="stat-grid" style={{ flex: 1, minWidth: 240 }}>
                <div className="stat-box">
                  <div className="stat-box-label">下行速率 (平均 / 峰值)</div>
                  <div className="stat-box-val mono" style={{ color: '#10b981' }}>
                    {(isRunning ? activeProgress.downloadMbps : latest?.downloadMbps || 0).toFixed(1)}
                    <span style={{ color: '#64748b', fontSize: 11 }}>
                      {' '}/ {(isRunning ? activeProgress.peakDownloadMbps : latest?.peakDownloadMbps || 0).toFixed(1)} Mbps
                    </span>
                  </div>
                </div>
                <div className="stat-box">
                  <div className="stat-box-label">上行速率 (平均 / 峰值)</div>
                  <div className="stat-box-val mono" style={{ color: '#c084fc' }}>
                    {(isRunning ? activeProgress.uploadMbps : latest?.uploadMbps || 0).toFixed(1)}
                    <span style={{ color: '#64748b', fontSize: 11 }}>
                      {' '}/ {(isRunning ? activeProgress.peakUploadMbps : latest?.peakUploadMbps || 0).toFixed(1)} Mbps
                    </span>
                  </div>
                </div>
                <div className="stat-box" style={{ gridColumn: '1 / -1' }}>
                  <div className="stat-box-label">Bufferbloat 缓冲膨胀（空闲 RTT → 满载 RTT）</div>
                  <div className="stat-box-val mono" style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                    <span>
                      {idleRtt.toFixed(1)} ms → {loadedRtt.toFixed(1)} ms
                    </span>
                    <span
                      className={`pill ${bloat > 40 ? 'prod' : bloat > 15 ? 'demo' : 'live'}`}
                    >
                      +{bloat.toFixed(1)} ms
                    </span>
                  </div>
                </div>
              </div>
            </div>

            <svg width="100%" viewBox={`0 0 ${W} ${H}`} style={{ display: 'block', background: '#060a12', borderRadius: 10, border: '1px solid rgba(148,163,184,0.12)' }}>
              {[0, 0.5, 1].map((frac) => {
                const y = H - 24 - frac * (H - 40);
                return (
                  <g key={frac}>
                    <line x1={32} y1={y} x2={W - 16} y2={y} stroke="rgba(148,163,184,0.1)" strokeDasharray="3 4" />
                    <text x={28} y={y + 3} textAnchor="end" fontSize={9.5} fill="#64748b" className="mono">
                      {(maxMbps * frac).toFixed(0)}
                    </text>
                  </g>
                );
              })}
              {dlPts && <polyline fill="none" stroke="#10b981" strokeWidth={2.2} points={dlPts} />}
              {ulPts && <polyline fill="none" stroke="#a855f7" strokeWidth={2.2} points={ulPts} />}
              <text x={40} y={14} fontSize={10} fill="#10b981">● 下行 Mbps</text>
              <text x={115} y={14} fontSize={10} fill="#a855f7">● 上行 Mbps</text>
              <text x={W - 18} y={H - 7} fontSize={9.5} fill="#64748b" textAnchor="end" className="mono">
                {maxT.toFixed(1)} s
              </text>
            </svg>
          </div>
        </div>
      </div>

      {/* History Comparison Table */}
      <div className="card">
        <div className="card-header">
          <div className="card-title">历史测速对比记录</div>
          <span className="pill">{snapshot.speedtests.length} 条</span>
        </div>
        <div className="card-body" style={{ padding: 0, overflowX: 'auto' }}>
          <table className="data-table">
            <thead>
              <tr>
                <th>时间</th>
                <th>目标节点</th>
                <th>引擎</th>
                <th>路径</th>
                <th>下行 (Mbps)</th>
                <th>上行 (Mbps)</th>
                <th>Bufferbloat</th>
                <th>耗时</th>
                <th>状态</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {snapshot.speedtests.length === 0 ? (
                <tr>
                  <td colSpan={10} style={{ textAlign: 'center', color: '#64748b', padding: 24 }}>
                    暂无测速记录，可先点击「开始带宽测速」跑一次本机回环自测或远端测速。
                  </td>
                </tr>
              ) : (
                snapshot.speedtests.map((st) => (
                  <tr key={st.id}>
                    <td className="mono" style={{ color: '#94a3b8' }}>
                      {formatTime(st.startedAt)}
                    </td>
                    <td>
                      <strong>{st.targetName}</strong>
                      <div className="mono" style={{ fontSize: 10.5, color: '#64748b' }}>{st.targetIP || '-'}</div>
                    </td>
                    <td className="mono" style={{ fontSize: 11 }}>{st.engine}</td>
                    <td>
                      <span className={`pill ${st.linkMode === 'derp' ? 'derp' : 'live'}`}>
                        {st.linkMode === 'derp' ? `DERP ${(st.derpRegion || '').toUpperCase()}` : st.linkMode}
                      </span>
                    </td>
                    <td className="mono" style={{ color: '#10b981', fontWeight: 700 }}>
                      {st.downloadMbps.toFixed(1)}
                    </td>
                    <td className="mono" style={{ color: '#c084fc', fontWeight: 700 }}>
                      {st.uploadMbps.toFixed(1)}
                    </td>
                    <td className="mono" style={{ fontSize: 11 }}>
                      {st.idleRttMs.toFixed(1)} → {st.loadedRttMs.toFixed(1)} (+{st.bufferbloatMs.toFixed(1)}ms)
                    </td>
                    <td className="mono" style={{ color: '#94a3b8' }}>{st.durationSec.toFixed(2)}s</td>
                    <td>
                      <span className={`pill ${st.status === 'completed' ? 'live' : 'prod'}`} title={st.error}>
                        {st.status}
                      </span>
                    </td>
                    <td>
                      <button className="btn sm" onClick={() => onDelete(st.id)}>
                        <Trash2 size={11} />
                      </button>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>

      {showProdConfirm && targetNode && (
        <div className="modal-backdrop" onClick={() => setShowProdConfirm(false)}>
          <div className="modal-box" onClick={(e) => e.stopPropagation()}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 15, fontWeight: 700, marginBottom: 8 }}>
              <ShieldAlert size={18} color="#f43f5e" />
              生产节点 SSH 测速确认
            </div>
            <div style={{ fontSize: 12.5, color: '#cbd5e1', marginBottom: 14 }}>
              <AlertTriangle size={13} style={{ verticalAlign: 'middle', color: '#f59e0b', marginRight: 5 }} />
              目标 <strong>{targetNode.displayName}</strong> 属于生产节点。该测速仅使用只读内存管道（<code>dd if=/dev/zero</code> / <code>of=/dev/null</code>），不写磁盘，但会短暂占用最多 {sizeMb}MB 网络带宽。是否继续？
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button className="btn" onClick={() => setShowProdConfirm(false)}>取消</button>
              <button className="btn danger" onClick={() => submitTest(true)}>确认并开始测速</button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
