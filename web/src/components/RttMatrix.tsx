import React, { useMemo, useState } from 'react';
import { Grid3X3, Play, ShieldAlert, AlertTriangle } from 'lucide-react';
import { EdgeState, Node, Snapshot } from '../types';
import { formatTime, rttCellBg, rttColor } from '../api';

type MetricMode = 'rtt' | 'jitter' | 'loss' | 'mode';

interface Props {
  snapshot: Snapshot;
  includeColdStandby: boolean;
  onSelectEdge: (edgeKey: string) => void;
  onRunMeshSweep: (sourceIds: string[], confirmProd: boolean) => Promise<void>;
}

export const RttMatrix: React.FC<Props> = ({
  snapshot,
  includeColdStandby,
  onSelectEdge,
  onRunMeshSweep,
}) => {
  const [metric, setMetric] = useState<MetricMode>('rtt');
  const [hoverRC, setHoverRC] = useState<{ r: string; c: string } | null>(null);
  const [selectedSources, setSelectedSources] = useState<string[]>([]);
  const [showSweepModal, setShowSweepModal] = useState(false);
  const [confirmProdChecked, setConfirmProdChecked] = useState(false);

  const nodes = useMemo(
    () =>
      snapshot.nodes.filter((n) => includeColdStandby || n.role !== 'cold-standby'),
    [snapshot.nodes, includeColdStandby]
  );

  const edgeMap = useMemo(() => {
    const m = new Map<string, EdgeState>();
    for (const e of snapshot.edges) m.set(e.key, e);
    return m;
  }, [snapshot.edges]);

  const sshCandidates = useMemo(
    () => nodes.filter((n) => !n.isSelf && n.online && (n.sshAlias || n.role === 'dev' || n.role === 'test' || n.isProduction)),
    [nodes]
  );

  const selectedHasProd = useMemo(
    () =>
      selectedSources.some((id) => {
        const n = snapshot.nodes.find((x) => x.id === id);
        return n?.isProduction;
      }),
    [selectedSources, snapshot.nodes]
  );

  const toggleSource = (id: string) => {
    setSelectedSources((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]
    );
  };

  const handleStartSweep = async () => {
    if (selectedSources.length === 0) return;
    if (selectedHasProd && !confirmProdChecked) return;
    await onRunMeshSweep(selectedSources, selectedHasProd ? confirmProdChecked : false);
    setShowSweepModal(false);
    setConfirmProdChecked(false);
  };

  const renderCell = (src: Node, dst: Node) => {
    if (src.id === dst.id) {
      return (
        <td key={dst.id} className="matrix-cell diag">
          <div className="cell-val">—</div>
        </td>
      );
    }
    const edge = edgeMap.get(`${src.id}->${dst.id}`);
    const isHL = hoverRC && (hoverRC.r === src.id || hoverRC.c === dst.id);

    if (!edge || edge.mode === 'offline') {
      return (
        <td
          key={dst.id}
          className={`matrix-cell ${isHL ? 'highlight' : ''}`}
          style={{ background: rttCellBg(0, 'offline'), color: '#64748b' }}
          onMouseEnter={() => setHoverRC({ r: src.id, c: dst.id })}
          onClick={() => edge && onSelectEdge(edge.key)}
        >
          <div className="cell-val">离线</div>
          <div className="cell-sub">100%</div>
        </td>
      );
    }

    const isEst = edge.provenance === 'derp-est';
    const color = rttColor(edge.rttMs, edge.mode, edge.lossPct);
    const bg = isEst ? 'rgba(30, 41, 59, 0.45)' : rttCellBg(edge.rttMs, edge.mode);

    let mainText = `${edge.rttMs.toFixed(edge.rttMs < 10 ? 1 : 0)}ms`;
    let subText = isEst ? '估算' : edge.mode === 'derp' ? `DERP ${(edge.derpRegion || '').toUpperCase()}` : '直连';

    if (metric === 'jitter') {
      mainText = isEst ? '—' : `${edge.jitterMs.toFixed(1)}ms`;
      subText = isEst ? '需SSH实测' : '抖动';
    } else if (metric === 'loss') {
      mainText = `${edge.lossPct.toFixed(1)}%`;
      subText = edge.lossPct >= 5 ? '告警' : '丢包';
    } else if (metric === 'mode') {
      mainText = isEst ? 'EST' : edge.mode === 'derp' ? 'DERP' : 'DIRECT';
      subText = edge.derpRegion ? edge.derpRegion.toUpperCase() : edge.endpoint ? 'P2P' : '—';
    }

    return (
      <td
        key={dst.id}
        className={`matrix-cell ${isEst ? 'est' : ''} ${isHL ? 'highlight' : ''}`}
        style={{ background: bg }}
        title={`${src.displayName} → ${dst.displayName}\n来源: ${edge.provenance}\nRTT: ${edge.rttMs}ms | 抖动: ${edge.jitterMs}ms | 丢包: ${edge.lossPct}%`}
        onMouseEnter={() => setHoverRC({ r: src.id, c: dst.id })}
        onClick={() => onSelectEdge(edge.key)}
      >
        <div className="cell-val mono" style={{ color: isEst ? '#94a3b8' : color }}>
          {mainText}
        </div>
        <div className="cell-sub" style={{ color: isEst ? '#64748b' : '#cbd5e1' }}>
          {subText}
        </div>
      </td>
    );
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div className="card">
        <div className="card-header">
          <div className="card-title">
            <Grid3X3 size={15} color="#06b6d4" />
            N × N 延迟热力矩阵
            <span className="pill">
              实线格 = LIVE 实测 · 虚线斜纹格 = DERP 估算
            </span>
          </div>
          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', alignItems: 'center' }}>
            <div className="tabs" style={{ padding: 2 }}>
              {(
                [
                  ['rtt', 'RTT (ms)'],
                  ['jitter', '抖动 (ms)'],
                  ['loss', '丢包 (%)'],
                  ['mode', '直连/DERP'],
                ] as const
              ).map(([k, label]) => (
                <button
                  key={k}
                  className={`tab-btn ${metric === k ? 'active' : ''}`}
                  style={{ padding: '4px 9px', fontSize: 11 }}
                  onClick={() => setMetric(k)}
                >
                  {label}
                </button>
              ))}
            </div>
            <button
              className="btn primary sm"
              disabled={snapshot.sweepRunning}
              onClick={() => {
                if (selectedSources.length === 0) {
                  setSelectedSources(
                    sshCandidates.filter((n) => !n.isProduction).map((n) => n.id)
                  );
                }
                setShowSweepModal(true);
              }}
            >
              <Play size={12} />
              {snapshot.sweepRunning ? '网格探测中...' : '全网只读 SSH 网格探测'}
            </button>
          </div>
        </div>

        <div className="card-body matrix-scroll" onMouseLeave={() => setHoverRC(null)}>
          <table className="matrix-table">
            <thead>
              <tr>
                <th className="row-head" style={{ fontSize: 10, color: '#64748b' }}>
                  源 \ 目标
                </th>
                {nodes.map((n) => (
                  <th
                    key={n.id}
                    style={{
                      color: hoverRC?.c === n.id ? '#22d3ee' : undefined,
                    }}
                  >
                    <div>{n.displayName.replace(' (本机)', '').replace(' (PROD-3)', '')}</div>
                    <div className="mono" style={{ fontSize: 9.5, color: '#64748b', fontWeight: 400 }}>
                      {n.tailscaleIP}
                    </div>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {nodes.map((src) => (
                <tr key={src.id}>
                  <th
                    className="row-head"
                    style={{
                      color: hoverRC?.r === src.id ? '#22d3ee' : undefined,
                    }}
                  >
                    <div>
                      {src.displayName}
                      {src.isSelf ? ' ★' : ''}
                    </div>
                    <div className="mono" style={{ fontSize: 9.5, color: '#64748b', fontWeight: 400 }}>
                      {src.tailscaleIP}
                    </div>
                  </th>
                  {nodes.map((dst) => renderCell(src, dst))}
                </tr>
              ))}
            </tbody>
          </table>
          {snapshot.lastSweepAt ? (
            <div style={{ marginTop: 10, fontSize: 11, color: '#64748b' }}>
              上次全网 SSH 网格探测时间：{formatTime(snapshot.lastSweepAt)}
            </div>
          ) : (
            <div style={{ marginTop: 10, fontSize: 11, color: '#64748b' }}>
              提示：默认探测仅从本机发起（零远端侵入）。虚线斜纹格为 DERP 估算基线；如需实测远端两两互通延迟，可点击右上角发起一次只读 `tailscale ping` 网格探测。
            </div>
          )}
        </div>
      </div>

      {showSweepModal && (
        <div className="modal-backdrop" onClick={() => setShowSweepModal(false)}>
          <div className="modal-box" onClick={(e) => e.stopPropagation()}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 15, fontWeight: 700, marginBottom: 8 }}>
              <ShieldAlert size={18} color="#f59e0b" />
              全网只读 SSH 网格探测确认
            </div>
            <div style={{ fontSize: 12, color: '#94a3b8', marginBottom: 12 }}>
              仅执行严格只读命令 <code className="mono">tailscale ping -c 2 / ping -c 3</code>，不会写入文件、不安装组件、不重启服务。
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 7, maxHeight: 240, overflowY: 'auto', marginBottom: 12 }}>
              {sshCandidates.map((n) => (
                <label
                  key={n.id}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    padding: '7px 10px',
                    borderRadius: 8,
                    background: 'rgba(15, 23, 42, 0.7)',
                    border: '1px solid rgba(148,163,184,0.16)',
                    cursor: 'pointer',
                  }}
                >
                  <span style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                    <input
                      type="checkbox"
                      checked={selectedSources.includes(n.id)}
                      onChange={() => toggleSource(n.id)}
                    />
                    <span>
                      <strong>{n.displayName}</strong>{' '}
                      <span className="mono" style={{ fontSize: 11, color: '#64748b' }}>
                        ({n.sshAlias || n.tailscaleIP})
                      </span>
                    </span>
                  </span>
                  {n.isProduction && <span className="pill prod">生产节点</span>}
                </label>
              ))}
            </div>

            {selectedHasProd && (
              <label
                style={{
                  display: 'flex',
                  gap: 8,
                  alignItems: 'flex-start',
                  padding: '9px 10px',
                  borderRadius: 8,
                  background: 'rgba(244, 63, 94, 0.12)',
                  border: '1px solid rgba(244, 63, 94, 0.35)',
                  marginBottom: 12,
                  fontSize: 11.5,
                  color: '#fecdd3',
                  cursor: 'pointer',
                }}
              >
                <input
                  type="checkbox"
                  checked={confirmProdChecked}
                  onChange={(e) => setConfirmProdChecked(e.target.checked)}
                  style={{ marginTop: 2 }}
                />
                <span>
                  <AlertTriangle size={12} style={{ verticalAlign: 'middle', marginRight: 4 }} />
                  我已确认：所选节点包含生产环境主机，允许从这些节点发起一次性只读 ping 探测。
                </span>
              </label>
            )}

            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button className="btn" onClick={() => setShowSweepModal(false)}>
                取消
              </button>
              <button
                className="btn primary"
                disabled={selectedSources.length === 0 || (selectedHasProd && !confirmProdChecked)}
                onClick={handleStartSweep}
              >
                开始只读探测 ({selectedSources.length} 源节点)
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
