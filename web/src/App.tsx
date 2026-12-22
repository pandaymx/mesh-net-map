import React, { useEffect, useState } from 'react';
import {
  Activity,
  Download,
  Gauge,
  Grid3X3,
  Network,
  Pause,
  Play,
  Radar,
  RefreshCw,
  TrendingUp,
} from 'lucide-react';
import { api } from './api';
import { Snapshot, SpeedtestProgress, SpeedtestResult, Node } from './types';
import { TopologyGraph } from './components/TopologyGraph';
import { NodeEdgeInspector } from './components/NodeEdgeInspector';
import { RttMatrix } from './components/RttMatrix';
import { TrendsAndDerp } from './components/TrendsAndDerp';
import { SpeedtestPanel } from './components/SpeedtestPanel';

type ActiveTab = 'topology' | 'matrix' | 'trends' | 'speedtest';

export default function App() {
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [tab, setTab] = useState<ActiveTab>('topology');
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [selectedEdgeKey, setSelectedEdgeKey] = useState<string | null>(null);
  const [probingNodeId, setProbingNodeId] = useState<string | null>(null);
  const [netcheckBusy, setNetcheckBusy] = useState(false);
  const [activeSpeedProg, setActiveSpeedProg] = useState<SpeedtestProgress | null>(null);
  const [speedTargetId, setSpeedTargetId] = useState<string | null>(null);
  const [sseConnected, setSseConnected] = useState(false);
  const [toast, setToast] = useState<{ msg: string; error?: boolean } | null>(null);

  const showToast = (msg: string, error = false) => {
    setToast({ msg, error });
    window.setTimeout(() => setToast(null), 3200);
  };

  useEffect(() => {
    api.getSnapshot().then(setSnapshot).catch((err) => showToast(err.message, true));

    const es = new EventSource('/api/events');
    es.onopen = () => setSseConnected(true);
    es.onerror = () => setSseConnected(false);

    const onSnap = (ev: MessageEvent) => {
      try {
        const data: Snapshot = JSON.parse(ev.data);
        setSnapshot(data);
      } catch {
        // ignore
      }
    };
    es.addEventListener('snapshot', onSnap);
    es.addEventListener('probe_tick', onSnap);
    es.addEventListener('netcheck', (ev: MessageEvent) => {
      try {
        const nc = JSON.parse(ev.data);
        setSnapshot((prev) => (prev ? { ...prev, netcheck: nc } : prev));
      } catch {
        // ignore
      }
    });
    es.addEventListener('speedtest_progress', (ev: MessageEvent) => {
      try {
        const p: SpeedtestProgress = JSON.parse(ev.data);
        setActiveSpeedProg(p);
      } catch {
        // ignore
      }
    });
    es.addEventListener('speedtest_done', (ev: MessageEvent) => {
      try {
        const done: SpeedtestResult = JSON.parse(ev.data);
        setActiveSpeedProg(null);
        setSnapshot((prev) => {
          if (!prev) return prev;
          const rest = prev.speedtests.filter((x) => x.id !== done.id);
          return { ...prev, speedtests: [done, ...rest] };
        });
        showToast(
          done.status === 'completed'
            ? `测速完成：下行 ${done.downloadMbps.toFixed(1)} / 上行 ${done.uploadMbps.toFixed(1)} Mbps`
            : `测速结束 (${done.status})：${done.error || ''}`,
          done.status === 'failed'
        );
      } catch {
        // ignore
      }
    });

    return () => {
      es.close();
    };
  }, []);

  if (!snapshot) {
    return (
      <div className="app-shell" style={{ display: 'grid', placeItems: 'center' }}>
        <div style={{ textAlign: 'center', color: '#94a3b8' }}>
          <Radar size={34} color="#06b6d4" style={{ marginBottom: 10 }} />
          <div>正在自动发现 Tailscale 私有网络节点...</div>
        </div>
      </div>
    );
  }

  const selectedNode = selectedNodeId
    ? snapshot.nodes.find((n) => n.id === selectedNodeId) || null
    : null;
  const selectedEdge = selectedEdgeKey
    ? snapshot.edges.find((e) => e.key === selectedEdgeKey) || null
    : null;

  const handleSelectNode = (id: string) => {
    setSelectedNodeId(id);
    setSelectedEdgeKey(null);
  };

  const handleSelectEdge = (key: string) => {
    setSelectedEdgeKey(key);
    setTab('topology');
  };

  const handleProbeNode = async (id: string) => {
    setProbingNodeId(id);
    try {
      await api.probeNode(id);
      showToast('单节点深度探测已完成');
    } catch (err: any) {
      showToast(err.message, true);
    } finally {
      setProbingNodeId(null);
    }
  };

  const handleSpeedtestNode = (node: Node) => {
    setSpeedTargetId(node.id);
    setTab('speedtest');
  };

  const handleTogglePause = async () => {
    try {
      await api.updateConfig({ paused: !snapshot.config.paused });
      showToast(snapshot.config.paused ? '已恢复自动探测' : '已暂停自动探测');
    } catch (err: any) {
      showToast(err.message, true);
    }
  };

  const handleToggleDemo = async () => {
    try {
      await api.updateConfig({ demoMode: !snapshot.demoMode });
      setSelectedNodeId(null);
      setSelectedEdgeKey(null);
      showToast(snapshot.demoMode ? '已切换至 LIVE 实测模式' : '已切换至 DEMO 演示模式');
    } catch (err: any) {
      showToast(err.message, true);
    }
  };

  const handleToggleCold = async () => {
    try {
      await api.updateConfig({ includeColdStandby: !snapshot.config.includeColdStandby });
    } catch (err: any) {
      showToast(err.message, true);
    }
  };

  const handleIntervalChange = async (intervalSec: number) => {
    try {
      await api.updateConfig({ intervalSec });
      showToast(`探测周期已调整为 ${intervalSec} 秒`);
    } catch (err: any) {
      showToast(err.message, true);
    }
  };

  const handleNetcheck = async () => {
    setNetcheckBusy(true);
    try {
      await api.runNetcheck();
      showToast('DERP Netcheck 已刷新');
    } catch (err: any) {
      showToast(err.message, true);
    } finally {
      setNetcheckBusy(false);
    }
  };

  const handleCopy = (text: string, label: string) => {
    navigator.clipboard?.writeText(text).then(
      () => showToast(`已复制 ${label}: ${text}`),
      () => showToast('复制失败', true)
    );
  };

  const sum = snapshot.summary;

  return (
    <div className="app-shell">
      {/* Topbar */}
      <header className="topbar">
        <div className="brand">
          <div className="brand-icon">
            <Radar size={19} />
          </div>
          <div>
            <div className="brand-title">
              mesh-net-map
              <span className={`pill ${snapshot.demoMode ? 'demo' : 'live'}`}>
                <span className="dot-pulse" />
                {snapshot.demoMode ? 'DEMO 演示' : 'LIVE 实测'}
              </span>
              {!sseConnected && <span className="pill prod">SSE 重连中</span>}
            </div>
            <div className="brand-sub mono">
              {snapshot.tailnetName || 'Tailscale Mesh'} · 自动拓扑探测 · 延迟热力矩阵 · 带宽测速仪
            </div>
          </div>
        </div>

        <div className="topbar-controls">
          <select
            value={snapshot.config.intervalSec}
            onChange={(e) => handleIntervalChange(Number(e.target.value))}
            title="自动探测间隔"
          >
            <option value={5}>5s 周期</option>
            <option value={10}>10s 周期</option>
            <option value={30}>30s 周期</option>
            <option value={60}>60s 周期</option>
          </select>

          <button className="btn" onClick={handleTogglePause}>
            {snapshot.config.paused ? <Play size={13} /> : <Pause size={13} />}
            {snapshot.config.paused ? '恢复' : '暂停'}
          </button>

          <button
            className="btn primary"
            onClick={() => {
              api.probeNow().then(() => showToast('已触发全量探测'));
            }}
          >
            <RefreshCw size={13} />
            立即探测
          </button>

          <button
            className={`btn ${snapshot.demoMode ? 'active' : ''}`}
            disabled={!snapshot.tailscaleAvailable && snapshot.demoMode}
            onClick={handleToggleDemo}
          >
            {snapshot.demoMode ? '切回实测' : '演示模式'}
          </button>

          <a className="btn" href="/api/report.md?download=1" style={{ textDecoration: 'none' }}>
            <Download size={13} />
            导出报告
          </a>
        </div>
      </header>

      <main className="main">
        {/* KPI Strip */}
        <section className="kpi-grid">
          <div className="kpi-card">
            <div className="kpi-label">在线节点</div>
            <div className="kpi-val mono">
              <span style={{ color: '#10b981' }}>{sum.onlineNodes}</span>
              <span style={{ color: '#64748b', fontSize: 14 }}> / {sum.totalNodes}</span>
            </div>
            <div className="kpi-sub">{snapshot.tailnetName || 'tailnet'}</div>
          </div>

          <div className="kpi-card">
            <div className="kpi-label">直连率 (Direct)</div>
            <div className="kpi-val mono" style={{ color: sum.directRatioPct >= 75 ? '#10b981' : '#f59e0b' }}>
              {sum.directRatioPct.toFixed(0)}%
            </div>
            <div className="kpi-sub">
              直连 {sum.directLinks} · DERP {sum.derpLinks} · 离线 {sum.offlineLinks}
            </div>
          </div>

          <div className="kpi-card">
            <div className="kpi-label">平均 RTT</div>
            <div className="kpi-val mono" style={{ color: '#06b6d4' }}>
              {sum.avgRttMs.toFixed(1)} <span style={{ fontSize: 12, color: '#64748b' }}>ms</span>
            </div>
            <div className="kpi-sub">
              {sum.bestNode ? `最快 ${sum.bestNode.displayName} (${sum.bestNode.rttMs.toFixed(1)}ms)` : '—'}
            </div>
          </div>

          <div className="kpi-card">
            <div className="kpi-label">平均丢包率</div>
            <div className="kpi-val mono" style={{ color: sum.avgLossPct >= 5 ? '#f43f5e' : '#10b981' }}>
              {sum.avgLossPct.toFixed(1)}%
            </div>
            <div className="kpi-sub">
              {sum.worstNode ? `最慢 ${sum.worstNode.displayName} (${sum.worstNode.rttMs.toFixed(1)}ms)` : '—'}
            </div>
          </div>

          <div className="kpi-card">
            <div className="kpi-label">首选 DERP</div>
            <div className="kpi-val mono" style={{ color: '#c084fc' }}>
              {snapshot.netcheck?.preferredDerpCode ? snapshot.netcheck.preferredDerpCode.toUpperCase() : '—'}
            </div>
            <div className="kpi-sub">
              {snapshot.netcheck?.regions?.[0]
                ? `最低 ${snapshot.netcheck.regions[0].latencyMs.toFixed(1)} ms`
                : '等待 netcheck'}
            </div>
          </div>

          <div className="kpi-card">
            <div className="kpi-label">最近测速吞吐</div>
            <div className="kpi-val mono" style={{ color: '#38bdf8' }}>
              {sum.lastSpeedMbps > 0 ? sum.lastSpeedMbps.toFixed(1) : '—'}
              {sum.lastSpeedMbps > 0 && <span style={{ fontSize: 12, color: '#64748b' }}> Mbps</span>}
            </div>
            <div className="kpi-sub">
              {activeSpeedProg ? `测速中 ${activeSpeedProg.progressPct.toFixed(0)}%` : `${snapshot.speedtests.length} 条历史记录`}
            </div>
          </div>
        </section>

        {/* Navigation Tabs */}
        <div className="tabs-bar">
          <div className="tabs">
            <button className={`tab-btn ${tab === 'topology' ? 'active' : ''}`} onClick={() => setTab('topology')}>
              <Network size={14} /> 拓扑总览
            </button>
            <button className={`tab-btn ${tab === 'matrix' ? 'active' : ''}`} onClick={() => setTab('matrix')}>
              <Grid3X3 size={14} /> RTT 热力矩阵
            </button>
            <button className={`tab-btn ${tab === 'trends' ? 'active' : ''}`} onClick={() => setTab('trends')}>
              <TrendingUp size={14} /> 趋势 & DERP
            </button>
            <button className={`tab-btn ${tab === 'speedtest' ? 'active' : ''}`} onClick={() => setTab('speedtest')}>
              <Gauge size={14} /> 带宽测速仪
            </button>
          </div>
          <div className="mono" style={{ fontSize: 11, color: '#64748b', display: 'flex', alignItems: 'center', gap: 6 }}>
            <Activity size={12} color="#10b981" />
            更新于 {new Date(snapshot.generatedAt).toLocaleTimeString('zh-CN', { hour12: false })}
          </div>
        </div>

        {/* Active View */}
        {tab === 'topology' && (
          <div className="topo-layout">
            <TopologyGraph
              snapshot={snapshot}
              selectedNodeId={selectedNodeId}
              selectedEdgeKey={selectedEdgeKey}
              onSelectNode={handleSelectNode}
              onSelectEdge={(key) => setSelectedEdgeKey(key)}
              includeColdStandby={snapshot.config.includeColdStandby}
              onToggleColdStandby={handleToggleCold}
            />
            <NodeEdgeInspector
              snapshot={snapshot}
              selectedNode={selectedNode}
              selectedEdge={selectedEdge}
              probingNodeId={probingNodeId}
              onProbeNode={handleProbeNode}
              onSpeedtestNode={handleSpeedtestNode}
              onCopy={handleCopy}
            />
          </div>
        )}

        {tab === 'matrix' && (
          <RttMatrix
            snapshot={snapshot}
            includeColdStandby={snapshot.config.includeColdStandby}
            onSelectEdge={handleSelectEdge}
            onRunMeshSweep={async (sourceIds, confirmProd) => {
              try {
                await api.runMeshSweep(sourceIds, confirmProd);
                showToast(`已启动 ${sourceIds.length} 个源节点的只读 SSH 网格探测`);
              } catch (err: any) {
                showToast(err.message, true);
              }
            }}
          />
        )}

        {tab === 'trends' && (
          <TrendsAndDerp
            snapshot={snapshot}
            netcheckBusy={netcheckBusy}
            onRunNetcheck={handleNetcheck}
          />
        )}

        {tab === 'speedtest' && (
          <SpeedtestPanel
            snapshot={snapshot}
            activeProgress={activeSpeedProg}
            preselectedTargetId={speedTargetId}
            onStart={async (payload) => {
              try {
                await api.startSpeedtest(payload);
                showToast('带宽测速已启动');
              } catch (err: any) {
                showToast(err.message, true);
              }
            }}
            onCancel={async (id) => {
              try {
                await api.cancelSpeedtest(id);
                showToast('正在取消测速');
              } catch (err: any) {
                showToast(err.message, true);
              }
            }}
            onDelete={async (id) => {
              try {
                await api.deleteSpeedtest(id);
                setSnapshot((prev) =>
                  prev ? { ...prev, speedtests: prev.speedtests.filter((x) => x.id !== id) } : prev
                );
              } catch (err: any) {
                showToast(err.message, true);
              }
            }}
          />
        )}
      </main>

      {toast && <div className={`toast ${toast.error ? 'error' : ''}`}>{toast.msg}</div>}
    </div>
  );
}
