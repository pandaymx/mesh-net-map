import React, { useMemo, useRef, useState } from 'react';
import {
  Network,
  RotateCcw,
  ZoomIn,
  ZoomOut,
  Eye,
  EyeOff,
  Radio,
  Share2,
} from 'lucide-react';
import { EdgeState, Node, Snapshot } from '../types';
import { rttColor } from '../api';

type LayoutMode = 'clusters' | 'radial' | 'force';

interface Props {
  snapshot: Snapshot;
  selectedNodeId: string | null;
  selectedEdgeKey: string | null;
  onSelectNode: (id: string) => void;
  onSelectEdge: (key: string) => void;
  includeColdStandby: boolean;
  onToggleColdStandby: () => void;
}

const VIEW_W = 1040;
const VIEW_H = 580;

const CLUSTER_META: Record<
  string,
  { label: string; x: number; y: number; w: number; h: number; stroke: string }
> = {
  workstation: {
    label: '个人 / 开发终端',
    x: 42,
    y: 44,
    w: 220,
    h: 215,
    stroke: 'rgba(6, 182, 212, 0.35)',
  },
  'dev-test': {
    label: '开发与测试环境',
    x: 42,
    y: 292,
    w: 220,
    h: 220,
    stroke: 'rgba(59, 130, 246, 0.35)',
  },
  'prod-cluster': {
    label: '生产主集群 (Production)',
    x: 735,
    y: 44,
    w: 265,
    h: 290,
    stroke: 'rgba(16, 185, 129, 0.42)',
  },
  'edge-gateway': {
    label: '边缘网关 & 冷备节点',
    x: 735,
    y: 360,
    w: 265,
    h: 190,
    stroke: 'rgba(245, 158, 11, 0.38)',
  },
};

function computeDefaultPositions(
  nodes: Node[],
  layout: LayoutMode,
  edges: EdgeState[],
  selfId: string
): Record<string, { x: number; y: number }> {
  const pos: Record<string, { x: number; y: number }> = {};
  if (layout === 'clusters') {
    const groups: Record<string, Node[]> = {
      workstation: [],
      'dev-test': [],
      'prod-cluster': [],
      'edge-gateway': [],
      other: [],
    };
    for (const n of nodes) {
      (groups[n.cluster] || groups.other).push(n);
    }
    const placeVertical = (list: Node[], cx: number, startY: number, stepY: number) => {
      list.forEach((n, i) => {
        pos[n.id] = { x: cx, y: startY + i * stepY };
      });
    };
    placeVertical(groups.workstation, 152, 118, 86);
    placeVertical(groups['dev-test'], 152, 366, 90);
    placeVertical(groups['prod-cluster'], 868, 116, 86);
    placeVertical(groups['edge-gateway'], 868, 424, 58);
    groups.other.forEach((n, i) => {
      pos[n.id] = { x: 520 + (i - (groups.other.length - 1) / 2) * 140, y: 495 };
    });
    return pos;
  }

  if (layout === 'radial') {
    const cx = VIEW_W / 2;
    const cy = VIEW_H / 2;
    const peers = nodes.filter((n) => n.id !== selfId);
    const selfNode = nodes.find((n) => n.id === selfId);
    if (selfNode) pos[selfNode.id] = { x: cx, y: cy };
    peers.forEach((n, idx) => {
      const angle = (idx / Math.max(1, peers.length)) * Math.PI * 2 - Math.PI / 2;
      const rx = 340;
      const ry = 215;
      pos[n.id] = {
        x: cx + Math.cos(angle) * rx,
        y: cy + Math.sin(angle) * ry,
      };
    });
    return pos;
  }

  // Latency-weighted ring layout ("Force"): closer RTT sits closer to self.
  const cx = VIEW_W / 2;
  const cy = VIEW_H / 2;
  const selfNode = nodes.find((n) => n.id === selfId);
  if (selfNode) pos[selfNode.id] = { x: cx, y: cy };
  const peers = nodes.filter((n) => n.id !== selfId);
  const edgeMap = new Map(edges.map((e) => [e.key, e]));
  peers.forEach((n, idx) => {
    const ed = edgeMap.get(`${selfId}->${n.id}`);
    const rtt = ed && ed.mode !== 'offline' ? Math.max(1, ed.rttMs) : 220;
    const norm = Math.min(1, Math.log10(rtt + 1) / Math.log10(260));
    const distX = 145 + norm * 285;
    const distY = 105 + norm * 145;
    const angle = (idx / Math.max(1, peers.length)) * Math.PI * 2 - Math.PI / 3;
    pos[n.id] = {
      x: cx + Math.cos(angle) * distX,
      y: cy + Math.sin(angle) * distY,
    };
  });
  return pos;
}

export const TopologyGraph: React.FC<Props> = ({
  snapshot,
  selectedNodeId,
  selectedEdgeKey,
  onSelectNode,
  onSelectEdge,
  includeColdStandby,
  onToggleColdStandby,
}) => {
  const [layout, setLayout] = useState<LayoutMode>('clusters');
  const [onlyOnline, setOnlyOnline] = useState(false);
  const [highlightDerp, setHighlightDerp] = useState(false);
  const [showMeshEdges, setShowMeshEdges] = useState(false);
  const [customPos, setCustomPos] = useState<Record<string, { x: number; y: number }>>({});
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [draggingNode, setDraggingNode] = useState<string | null>(null);
  const [panning, setPanning] = useState<{ x: number; y: number; ox: number; oy: number } | null>(null);
  const svgRef = useRef<SVGSVGElement | null>(null);

  const visibleNodes = useMemo(() => {
    return snapshot.nodes.filter((n) => {
      if (!includeColdStandby && n.role === 'cold-standby') return false;
      if (onlyOnline && !n.online && !n.isSelf) return false;
      return true;
    });
  }, [snapshot.nodes, includeColdStandby, onlyOnline]);

  const visibleIds = useMemo(() => new Set(visibleNodes.map((n) => n.id)), [visibleNodes]);

  const basePositions = useMemo(
    () => computeDefaultPositions(visibleNodes, layout, snapshot.edges, snapshot.selfId),
    [visibleNodes, layout, snapshot.edges, snapshot.selfId]
  );

  const nodePos = useMemo(() => {
    const out: Record<string, { x: number; y: number }> = { ...basePositions };
    for (const id of Object.keys(customPos)) {
      if (out[id]) out[id] = customPos[id];
    }
    return out;
  }, [basePositions, customPos]);

  const displayEdges = useMemo(() => {
    return snapshot.edges.filter((e) => {
      if (!visibleIds.has(e.srcId) || !visibleIds.has(e.dstId)) return false;
      if (showMeshEdges) {
        return e.srcId < e.dstId || e.srcId === snapshot.selfId;
      }
      return e.srcId === snapshot.selfId;
    });
  }, [snapshot.edges, visibleIds, showMeshEdges, snapshot.selfId]);

  // Active DERP relay hubs for routing dashed relay arcs visually.
  const activeDerpHubs = useMemo(() => {
    const codes = new Set<string>();
    for (const e of displayEdges) {
      if (e.mode === 'derp' && e.derpRegion) codes.add(e.derpRegion.toLowerCase());
    }
    const list = Array.from(codes);
    const hubs: Record<string, { x: number; y: number; code: string }> = {};
    list.forEach((code, idx) => {
      const yBase = layout === 'clusters' ? 230 : 120;
      const offset = (idx - (list.length - 1) / 2) * 86;
      hubs[code] = {
        x: VIEW_W / 2,
        y: Math.max(95, Math.min(VIEW_H - 95, yBase + offset)),
        code: code.toUpperCase(),
      };
    });
    return hubs;
  }, [displayEdges, layout]);

  const toSvgCoords = (clientX: number, clientY: number) => {
    const svg = svgRef.current;
    if (!svg) return { x: 0, y: 0 };
    const rect = svg.getBoundingClientRect();
    const sx = ((clientX - rect.left) / rect.width) * VIEW_W;
    const sy = ((clientY - rect.top) / rect.height) * VIEW_H;
    return {
      x: (sx - pan.x) / zoom,
      y: (sy - pan.y) / zoom,
    };
  };

  const handleMouseMove = (e: React.MouseEvent<SVGSVGElement>) => {
    if (draggingNode) {
      const pt = toSvgCoords(e.clientX, e.clientY);
      setCustomPos((prev) => ({ ...prev, [draggingNode]: pt }));
      return;
    }
    if (panning) {
      const svg = svgRef.current;
      if (!svg) return;
      const rect = svg.getBoundingClientRect();
      const dx = ((e.clientX - panning.x) / rect.width) * VIEW_W;
      const dy = ((e.clientY - panning.y) / rect.height) * VIEW_H;
      setPan({ x: panning.ox + dx, y: panning.oy + dy });
    }
  };

  const handleMouseUp = () => {
    setDraggingNode(null);
    setPanning(null);
  };

  const handleWheel = (e: React.WheelEvent<SVGSVGElement>) => {
    e.preventDefault();
    const factor = e.deltaY < 0 ? 1.1 : 0.9;
    setZoom((z) => Math.max(0.55, Math.min(2.2, Number((z * factor).toFixed(2)))));
  };

  const resetView = () => {
    setCustomPos({});
    setZoom(1);
    setPan({ x: 0, y: 0 });
  };

  const roleStroke = (n: Node) => {
    if (n.isSelf) return '#22d3ee';
    if (!n.online) return '#475569';
    if (n.role === 'prod-cluster') return '#10b981';
    if (n.role === 'prod-entry') return '#f59e0b';
    if (n.role === 'dev' || n.role === 'test') return '#3b82f6';
    return '#94a3b8';
  };

  return (
    <div className="card">
      <div className="card-header">
        <div className="card-title">
          <Network size={15} color="#06b6d4" />
          实时私有网状拓扑图
          <span className="pill">{visibleNodes.length} 节点</span>
        </div>
        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', alignItems: 'center' }}>
          <div className="tabs" style={{ padding: 2 }}>
            {(
              [
                ['clusters', '集群分组'],
                ['radial', '本机星型'],
                ['force', '延迟引力'],
              ] as const
            ).map(([k, label]) => (
              <button
                key={k}
                className={`tab-btn ${layout === k ? 'active' : ''}`}
                style={{ padding: '4px 9px', fontSize: 11 }}
                onClick={() => {
                  setLayout(k);
                  setCustomPos({});
                }}
              >
                {label}
              </button>
            ))}
          </div>
          <button
            className={`btn sm ${!includeColdStandby ? 'active' : ''}`}
            onClick={onToggleColdStandby}
            title="显示或隐藏冷备/容灾节点"
          >
            {includeColdStandby ? <Eye size={12} /> : <EyeOff size={12} />}
            {includeColdStandby ? '含冷备' : '隐藏冷备'}
          </button>
          <button
            className={`btn sm ${onlyOnline ? 'active' : ''}`}
            onClick={() => setOnlyOnline((v) => !v)}
          >
            仅在线
          </button>
          <button
            className={`btn sm ${highlightDerp ? 'active' : ''}`}
            onClick={() => setHighlightDerp((v) => !v)}
          >
            <Radio size={12} />
            高亮 DERP
          </button>
          <button
            className={`btn sm ${showMeshEdges ? 'active' : ''}`}
            onClick={() => setShowMeshEdges((v) => !v)}
          >
            <Share2 size={12} />
            全网边
          </button>
          <button className="btn sm" onClick={() => setZoom((z) => Math.min(2.2, z + 0.15))}>
            <ZoomIn size={12} />
          </button>
          <button className="btn sm" onClick={() => setZoom((z) => Math.max(0.55, z - 0.15))}>
            <ZoomOut size={12} />
          </button>
          <button className="btn sm" onClick={resetView} title="重置布局与缩放">
            <RotateCcw size={12} />
          </button>
        </div>
      </div>

      <div className="topo-canvas-wrap">
        <svg
          ref={svgRef}
          className="topo-svg"
          viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
          onMouseMove={handleMouseMove}
          onMouseUp={handleMouseUp}
          onMouseLeave={handleMouseUp}
          onWheel={handleWheel}
          onMouseDown={(e) => {
            if ((e.target as Element).tagName === 'svg' || (e.target as Element).classList.contains('bg-hit')) {
              setPanning({ x: e.clientX, y: e.clientY, ox: pan.x, oy: pan.y });
            }
          }}
        >
          <defs>
            <filter id="glowEmerald" x="-40%" y="-40%" width="180%" height="180%">
              <feGaussianBlur stdDeviation="3.5" result="blur" />
              <feMerge>
                <feMergeNode in="blur" />
                <feMergeNode in="SourceGraphic" />
              </feMerge>
            </filter>
            <filter id="glowViolet" x="-40%" y="-40%" width="180%" height="180%">
              <feGaussianBlur stdDeviation="4" result="blur" />
              <feMerge>
                <feMergeNode in="blur" />
                <feMergeNode in="SourceGraphic" />
              </feMerge>
            </filter>
          </defs>

          <rect className="bg-hit" x="0" y="0" width={VIEW_W} height={VIEW_H} fill="transparent" />

          <g transform={`translate(${pan.x}, ${pan.y}) scale(${zoom})`}>
            {/* Cluster boundaries in clusters mode */}
            {layout === 'clusters' &&
              Object.entries(CLUSTER_META).map(([key, box]) => {
                const hasAny = visibleNodes.some((n) => n.cluster === key);
                if (!hasAny) return null;
                return (
                  <g key={key}>
                    <rect
                      x={box.x}
                      y={box.y}
                      width={box.w}
                      height={box.h}
                      rx={16}
                      fill="rgba(15, 23, 42, 0.36)"
                      stroke={box.stroke}
                      strokeWidth={1.2}
                      strokeDasharray="6 5"
                    />
                    <text
                      x={box.x + 14}
                      y={box.y + 22}
                      fill="#94a3b8"
                      fontSize={11}
                      fontWeight={600}
                    >
                      {box.label}
                    </text>
                  </g>
                );
              })}

            {/* Edges */}
            {displayEdges.map((edge) => {
              const p1 = nodePos[edge.srcId];
              const p2 = nodePos[edge.dstId];
              if (!p1 || !p2) return null;

              const isSelected = selectedEdgeKey === edge.key;
              const isMeshExtra = edge.srcId !== snapshot.selfId;
              const color = rttColor(edge.rttMs, edge.mode, edge.lossPct);
              const dimmed =
                (highlightDerp && edge.mode !== 'derp') ||
                (isMeshExtra && !isSelected && edge.provenance === 'derp-est');

              const hub =
                edge.mode === 'derp' && edge.derpRegion
                  ? activeDerpHubs[edge.derpRegion.toLowerCase()]
                  : undefined;

              let pathD = '';
              let lx = (p1.x + p2.x) / 2;
              let ly = (p1.y + p2.y) / 2;
              if (hub) {
                pathD = `M ${p1.x} ${p1.y} Q ${hub.x} ${hub.y} ${p2.x} ${p2.y}`;
                lx = 0.25 * p1.x + 0.5 * hub.x + 0.25 * p2.x;
                ly = 0.25 * p1.y + 0.5 * hub.y + 0.25 * p2.y;
              } else {
                const mx = (p1.x + p2.x) / 2;
                const my = (p1.y + p2.y) / 2;
                const dx = p2.x - p1.x;
                const dy = p2.y - p1.y;
                const dist = Math.hypot(dx, dy) || 1;
                const bend = isMeshExtra ? 18 : Math.min(34, dist * 0.08);
                const cx = mx - (dy / dist) * bend;
                const cy = my + (dx / dist) * bend;
                pathD = `M ${p1.x} ${p1.y} Q ${cx} ${cy} ${p2.x} ${p2.y}`;
                lx = 0.25 * p1.x + 0.5 * cx + 0.25 * p2.x;
                ly = 0.25 * p1.y + 0.5 * cy + 0.25 * p2.y;
              }

              const durSec =
                edge.mode === 'offline'
                  ? 0
                  : Math.max(1.2, Math.min(5.5, 1.0 + edge.rttMs / 45));

              return (
                <g
                  key={edge.key}
                  style={{ cursor: 'pointer', opacity: dimmed ? 0.2 : 1, transition: 'opacity 0.2s' }}
                  onClick={() => onSelectEdge(edge.key)}
                >
                  <path d={pathD} fill="none" stroke="transparent" strokeWidth={14} />
                  <path
                    id={`edge-path-${edge.key.replace(/[^a-zA-Z0-9_-]/g, '_')}`}
                    d={pathD}
                    fill="none"
                    stroke={color}
                    strokeWidth={isSelected ? 3.4 : isMeshExtra ? 1.4 : edge.mode === 'derp' ? 2.2 : 2.1}
                    strokeOpacity={edge.mode === 'offline' ? 0.35 : isSelected ? 1 : 0.78}
                    className={edge.mode === 'derp' ? 'edge-derp-anim' : undefined}
                    strokeDasharray={
                      edge.mode === 'offline'
                        ? '3 6'
                        : edge.provenance === 'derp-est'
                          ? '4 4'
                          : undefined
                    }
                  />
                  {edge.mode !== 'offline' && !isMeshExtra && (
                    <circle r={isSelected ? 4 : 3} fill={color} filter={edge.mode === 'derp' ? 'url(#glowViolet)' : 'url(#glowEmerald)'}>
                      <animateMotion dur={`${durSec}s`} repeatCount="indefinite" path={pathD} />
                    </circle>
                  )}
                  {!isMeshExtra && edge.mode !== 'offline' && (
                    <g transform={`translate(${lx}, ${ly})`}>
                      <rect
                        x={-34}
                        y={-11}
                        width={68}
                        height={21}
                        rx={10}
                        fill="#080e1c"
                        stroke={isSelected ? '#f8fafc' : color}
                        strokeWidth={isSelected ? 1.5 : 1}
                        strokeOpacity={0.85}
                      />
                      <text
                        textAnchor="middle"
                        y={3.5}
                        fontSize={10}
                        fontWeight={700}
                        fill={color}
                        className="mono"
                      >
                        {edge.mode === 'derp' && edge.derpRegion
                          ? `${edge.derpRegion.toUpperCase()} ${edge.rttMs.toFixed(0)}`
                          : `${edge.rttMs.toFixed(edge.rttMs < 10 ? 1 : 0)} ms`}
                      </text>
                    </g>
                  )}
                </g>
              );
            })}

            {/* DERP Relay Hubs */}
            {Object.values(activeDerpHubs).map((hub) => (
              <g key={hub.code} transform={`translate(${hub.x}, ${hub.y})`}>
                <rect
                  x={-54}
                  y={-22}
                  width={108}
                  height={44}
                  rx={22}
                  fill="rgba(88, 28, 135, 0.35)"
                  stroke="rgba(192, 132, 252, 0.72)"
                  strokeWidth={1.5}
                  strokeDasharray="5 3"
                  filter="url(#glowViolet)"
                />
                <text textAnchor="middle" y={-3} fontSize={10} fill="#e9d5ff" fontWeight={700}>
                  DERP 中继枢纽
                </text>
                <text textAnchor="middle" y={12} fontSize={11} fill="#d8b4fe" className="mono" fontWeight={700}>
                  {hub.code}
                </text>
              </g>
            ))}

            {/* Nodes */}
            {visibleNodes.map((n) => {
              const p = nodePos[n.id];
              if (!p) return null;
              const isSelected = selectedNodeId === n.id;
              const stroke = roleStroke(n);
              const nodeW = 192;
              const nodeH = 54;
              return (
                <g
                  key={n.id}
                  transform={`translate(${p.x}, ${p.y})`}
                  style={{ cursor: draggingNode === n.id ? 'grabbing' : 'grab' }}
                  onMouseDown={(e) => {
                    e.stopPropagation();
                    setDraggingNode(n.id);
                    onSelectNode(n.id);
                  }}
                >
                  {isSelected && (
                    <rect
                      x={-nodeW / 2 - 4}
                      y={-nodeH / 2 - 4}
                      width={nodeW + 8}
                      height={nodeH + 8}
                      rx={14}
                      fill="none"
                      stroke="#22d3ee"
                      strokeWidth={1.6}
                      strokeOpacity={0.85}
                    />
                  )}
                  <rect
                    x={-nodeW / 2}
                    y={-nodeH / 2}
                    width={nodeW}
                    height={nodeH}
                    rx={11}
                    fill={n.online ? '#0f172a' : 'rgba(15, 23, 42, 0.6)'}
                    stroke={stroke}
                    strokeWidth={n.isSelf ? 2 : 1.3}
                    strokeOpacity={n.online ? 0.92 : 0.45}
                  />
                  <circle
                    cx={-nodeW / 2 + 16}
                    cy={-6}
                    r={4.5}
                    fill={n.online ? stroke : '#475569'}
                  />
                  <text
                    x={-nodeW / 2 + 27}
                    y={-2}
                    fill={n.online ? '#f1f5f9' : '#94a3b8'}
                    fontSize={12}
                    fontWeight={700}
                  >
                    {n.displayName.length > 18 ? n.displayName.slice(0, 17) + '…' : n.displayName}
                  </text>
                  {n.isProduction && (
                    <g transform={`translate(${nodeW / 2 - 22}, -10)`}>
                      <rect x={-16} y={-8} width={32} height={15} rx={6} fill="rgba(244, 63, 94, 0.2)" stroke="rgba(244, 63, 94, 0.55)" strokeWidth={0.8} />
                      <text textAnchor="middle" y={3} fontSize={8.5} fill="#fda4af" fontWeight={700}>
                        PROD
                      </text>
                    </g>
                  )}
                  <text
                    x={-nodeW / 2 + 14}
                    y={15}
                    fill="#64748b"
                    fontSize={10}
                    className="mono"
                  >
                    {n.tailscaleIP} · {n.homeDerp ? n.homeDerp.toUpperCase() : n.os}
                  </text>
                </g>
              );
            })}
          </g>
        </svg>

        <div className="topo-legend">
          <span className="legend-item">
            <span className="legend-line" style={{ background: '#10b981' }} /> 直连 &lt;15ms
          </span>
          <span className="legend-item">
            <span className="legend-line" style={{ background: '#06b6d4' }} /> 15–50ms
          </span>
          <span className="legend-item">
            <span className="legend-line" style={{ background: '#f59e0b' }} /> 50–120ms
          </span>
          <span className="legend-item">
            <span className="legend-line" style={{ background: '#f43f5e' }} /> &gt;120ms/丢包
          </span>
          <span className="legend-item">
            <span className="legend-line dashed" /> DERP 中继
          </span>
          <span className="legend-item" style={{ color: '#64748b' }}>
            可拖拽节点 · 滚轮缩放 · 点击查看详情
          </span>
        </div>
      </div>
    </div>
  );
};
