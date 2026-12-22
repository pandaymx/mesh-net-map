export type NodeRole =
  | 'dev'
  | 'test'
  | 'prod-cluster'
  | 'prod-entry'
  | 'cold-standby'
  | 'workstation'
  | 'other';

export type ClusterGroup =
  | 'workstation'
  | 'dev-test'
  | 'prod-cluster'
  | 'edge-gateway'
  | 'other';

export type LinkMode = 'direct' | 'derp' | 'offline' | 'estimated' | 'unknown';
export type DataProvenance = 'live' | 'derp-est' | 'sim';

export interface Node {
  id: string;
  hostName: string;
  displayName: string;
  dnsName: string;
  tailscaleIP: string;
  tailscaleIPv6?: string;
  os: string;
  online: boolean;
  active: boolean;
  isSelf: boolean;
  role: NodeRole;
  cluster: ClusterGroup;
  roleLabel: string;
  tags?: string[];
  curAddr?: string;
  homeDerp?: string;
  homeDerpName?: string;
  rxBytes: number;
  txBytes: number;
  lastHandshake?: string;
  lastSeen?: string;
  sshAlias?: string;
  isProduction: boolean;
  agentUrl?: string;
}

export interface ProbeSample {
  timestamp: number;
  rttMs: number;
  minRttMs: number;
  maxRttMs: number;
  jitterMs: number;
  lossPct: number;
  mode: LinkMode;
  derpRegion?: string;
  endpoint?: string;
  provenance: DataProvenance;
}

export interface EdgeState {
  key: string;
  srcId: string;
  dstId: string;
  mode: LinkMode;
  provenance: DataProvenance;
  derpRegion?: string;
  derpName?: string;
  endpoint?: string;
  rttMs: number;
  minRttMs: number;
  avgRttMs: number;
  p95RttMs: number;
  maxRttMs: number;
  jitterMs: number;
  lossPct: number;
  upgradedFromDerp: boolean;
  lastUpdated: number;
  samples: ProbeSample[];
}

export interface DerpRegionInfo {
  id: number;
  code: string;
  name: string;
  latencyMs: number;
  preferred: boolean;
}

export interface NetcheckInfo {
  updatedAt: number;
  udp: boolean;
  ipv6: boolean;
  ipv4: boolean;
  mappingVariesByDestIP: boolean | null;
  upnp: boolean;
  pmp: boolean;
  pcp: boolean;
  preferredDerp: number;
  preferredDerpCode: string;
  regions: DerpRegionInfo[];
}

export interface PathEvent {
  id: string;
  timestamp: number;
  severity: 'info' | 'warn' | 'critical';
  type: string;
  srcId?: string;
  dstId?: string;
  message: string;
}

export interface SpeedSample {
  elapsedSec: number;
  downloadMbps: number;
  uploadMbps: number;
  rttMs: number;
}

export interface SpeedtestProgress {
  id: string;
  targetId: string;
  targetName: string;
  targetIP: string;
  engine: string;
  direction: string;
  phase: 'idle' | 'download' | 'upload' | 'done';
  status: string;
  linkMode: LinkMode;
  derpRegion?: string;
  progressPct: number;
  currentMbps: number;
  downloadMbps: number;
  uploadMbps: number;
  peakDownloadMbps: number;
  peakUploadMbps: number;
  idleRttMs: number;
  loadedRttMs: number;
  bufferbloatMs: number;
  bytesTransferred: number;
  durationSec: number;
  samples: SpeedSample[];
  error?: string;
  startedAt: number;
}

export interface SpeedtestResult {
  id: string;
  targetId: string;
  targetName: string;
  targetIP: string;
  engine: string;
  direction: string;
  status: 'running' | 'completed' | 'failed' | 'cancelled';
  linkMode: LinkMode;
  derpRegion?: string;
  downloadMbps: number;
  uploadMbps: number;
  peakDownloadMbps: number;
  peakUploadMbps: number;
  idleRttMs: number;
  loadedRttMs: number;
  bufferbloatMs: number;
  bytesTransferred: number;
  durationSec: number;
  samples: SpeedSample[];
  error?: string;
  startedAt: number;
  finishedAt: number;
}

export interface ProbeConfig {
  intervalSec: number;
  paused: boolean;
  demoMode: boolean;
  includeColdStandby: boolean;
  sshMeshNodes?: string[];
}

export interface NodeSummaryRef {
  id: string;
  displayName: string;
  rttMs: number;
  mode: string;
}

export interface SnapshotSummary {
  totalNodes: number;
  onlineNodes: number;
  directLinks: number;
  derpLinks: number;
  offlineLinks: number;
  directRatioPct: number;
  avgRttMs: number;
  avgLossPct: number;
  bestNode?: NodeSummaryRef;
  worstNode?: NodeSummaryRef;
  lastSpeedMbps: number;
}

export interface Snapshot {
  generatedAt: number;
  tailnetName: string;
  selfId: string;
  demoMode: boolean;
  tailscaleBin: string;
  tailscaleAvailable: boolean;
  config: ProbeConfig;
  nodes: Node[];
  edges: EdgeState[];
  netcheck?: NetcheckInfo;
  events: PathEvent[];
  speedtests: SpeedtestResult[];
  summary: SnapshotSummary;
  lastSweepAt?: number;
  sweepRunning: boolean;
}
