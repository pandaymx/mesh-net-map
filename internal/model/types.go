// Package model defines the data structures shared across mesh-net-map probes, APIs, and snapshots.
package model

type NodeRole string

const (
	RoleDev         NodeRole = "dev"
	RoleTest        NodeRole = "test"
	RoleProdCluster NodeRole = "prod-cluster"
	RoleProdEntry   NodeRole = "prod-entry"
	RoleColdStandby NodeRole = "cold-standby"
	RoleWorkstation NodeRole = "workstation"
	RoleOther       NodeRole = "other"
)

type ClusterGroup string

const (
	ClusterWorkstation ClusterGroup = "workstation"
	ClusterDevTest     ClusterGroup = "dev-test"
	ClusterProd        ClusterGroup = "prod-cluster"
	ClusterEdge        ClusterGroup = "edge-gateway"
	ClusterOther       ClusterGroup = "other"
)

type LinkMode string

const (
	LinkDirect    LinkMode = "direct"
	LinkDERP      LinkMode = "derp"
	LinkOffline   LinkMode = "offline"
	LinkEstimated LinkMode = "estimated"
	LinkUnknown   LinkMode = "unknown"
)

type DataProvenance string

const (
	ProvenanceLive    DataProvenance = "live"
	ProvenanceDerpEst DataProvenance = "derp-est"
	ProvenanceSim     DataProvenance = "sim"
)

type Node struct {
	ID            string       `json:"id"`
	HostName      string       `json:"hostName"`
	DisplayName   string       `json:"displayName"`
	DNSName       string       `json:"dnsName"`
	TailscaleIP   string       `json:"tailscaleIP"`
	TailscaleIPv6 string       `json:"tailscaleIPv6,omitempty"`
	OS            string       `json:"os"`
	Online        bool         `json:"online"`
	Active        bool         `json:"active"`
	IsSelf        bool         `json:"isSelf"`
	Role          NodeRole     `json:"role"`
	Cluster       ClusterGroup `json:"cluster"`
	RoleLabel     string       `json:"roleLabel"`
	Tags          []string     `json:"tags,omitempty"`
	CurAddr       string       `json:"curAddr,omitempty"`
	HomeDERP      string       `json:"homeDerp,omitempty"`
	HomeDERPName  string       `json:"homeDerpName,omitempty"`
	RxBytes       int64        `json:"rxBytes"`
	TxBytes       int64        `json:"txBytes"`
	LastHandshake string       `json:"lastHandshake,omitempty"`
	LastSeen      string       `json:"lastSeen,omitempty"`
	SSHAlias      string       `json:"sshAlias,omitempty"`
	IsProduction  bool         `json:"isProduction"`
	AgentURL      string       `json:"agentUrl,omitempty"`
}

type ProbeSample struct {
	Timestamp  int64          `json:"timestamp"`
	RttMs      float64        `json:"rttMs"`
	MinRttMs   float64        `json:"minRttMs"`
	MaxRttMs   float64        `json:"maxRttMs"`
	JitterMs   float64        `json:"jitterMs"`
	LossPct    float64        `json:"lossPct"`
	Mode       LinkMode       `json:"mode"`
	DerpRegion string         `json:"derpRegion,omitempty"`
	Endpoint   string         `json:"endpoint,omitempty"`
	Provenance DataProvenance `json:"provenance"`
}

type EdgeState struct {
	Key              string         `json:"key"`
	SrcID            string         `json:"srcId"`
	DstID            string         `json:"dstId"`
	Mode             LinkMode       `json:"mode"`
	Provenance       DataProvenance `json:"provenance"`
	DerpRegion       string         `json:"derpRegion,omitempty"`
	DerpName         string         `json:"derpName,omitempty"`
	Endpoint         string         `json:"endpoint,omitempty"`
	RttMs            float64        `json:"rttMs"`
	MinRttMs         float64        `json:"minRttMs"`
	AvgRttMs         float64        `json:"avgRttMs"`
	P95RttMs         float64        `json:"p95RttMs"`
	MaxRttMs         float64        `json:"maxRttMs"`
	JitterMs         float64        `json:"jitterMs"`
	LossPct          float64        `json:"lossPct"`
	UpgradedFromDERP bool           `json:"upgradedFromDerp"`
	LastUpdated      int64          `json:"lastUpdated"`
	Samples          []ProbeSample  `json:"samples"`
}

type DerpRegionInfo struct {
	ID        int     `json:"id"`
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	LatencyMs float64 `json:"latencyMs"`
	Preferred bool    `json:"preferred"`
}

type NetcheckInfo struct {
	UpdatedAt             int64            `json:"updatedAt"`
	UDP                   bool             `json:"udp"`
	IPv6                  bool             `json:"ipv6"`
	IPv4                  bool             `json:"ipv4"`
	MappingVariesByDestIP *bool            `json:"mappingVariesByDestIP"`
	UPnP                  bool             `json:"upnp"`
	PMP                   bool             `json:"pmp"`
	PCP                   bool             `json:"pcp"`
	PreferredDERP         int              `json:"preferredDerp"`
	PreferredDERPCode     string           `json:"preferredDerpCode"`
	Regions               []DerpRegionInfo `json:"regions"`
}

type PathEvent struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
	Severity  string `json:"severity"` // info | warn | critical
	Type      string `json:"type"`     // path_upgrade | derp_fallback | loss_spike | rtt_spike | node_online | node_offline | mesh_sweep
	SrcID     string `json:"srcId,omitempty"`
	DstID     string `json:"dstId,omitempty"`
	Message   string `json:"message"`
}

type SpeedSample struct {
	ElapsedSec   float64 `json:"elapsedSec"`
	DownloadMbps float64 `json:"downloadMbps"`
	UploadMbps   float64 `json:"uploadMbps"`
	RttMs        float64 `json:"rttMs"`
}

type SpeedtestProgress struct {
	ID               string        `json:"id"`
	TargetID         string        `json:"targetId"`
	TargetName       string        `json:"targetName"`
	TargetIP         string        `json:"targetIP"`
	Engine           string        `json:"engine"`
	Direction        string        `json:"direction"`
	Phase            string        `json:"phase"` // idle | download | upload | done
	Status           string        `json:"status"`
	LinkMode         LinkMode      `json:"linkMode"`
	DerpRegion       string        `json:"derpRegion,omitempty"`
	ProgressPct      float64       `json:"progressPct"`
	CurrentMbps      float64       `json:"currentMbps"`
	DownloadMbps     float64       `json:"downloadMbps"`
	UploadMbps       float64       `json:"uploadMbps"`
	PeakDownloadMbps float64       `json:"peakDownloadMbps"`
	PeakUploadMbps   float64       `json:"peakUploadMbps"`
	IdleRttMs        float64       `json:"idleRttMs"`
	LoadedRttMs      float64       `json:"loadedRttMs"`
	BufferbloatMs    float64       `json:"bufferbloatMs"`
	BytesTransferred int64         `json:"bytesTransferred"`
	DurationSec      float64       `json:"durationSec"`
	Samples          []SpeedSample `json:"samples"`
	Error            string        `json:"error,omitempty"`
	StartedAt        int64         `json:"startedAt"`
}

type SpeedtestResult struct {
	ID               string        `json:"id"`
	TargetID         string        `json:"targetId"`
	TargetName       string        `json:"targetName"`
	TargetIP         string        `json:"targetIP"`
	Engine           string        `json:"engine"` // agent_http | ssh_pipe | http_url | loopback
	Direction        string        `json:"direction"`
	Status           string        `json:"status"` // running | completed | failed | cancelled
	LinkMode         LinkMode      `json:"linkMode"`
	DerpRegion       string        `json:"derpRegion,omitempty"`
	DownloadMbps     float64       `json:"downloadMbps"`
	UploadMbps       float64       `json:"uploadMbps"`
	PeakDownloadMbps float64       `json:"peakDownloadMbps"`
	PeakUploadMbps   float64       `json:"peakUploadMbps"`
	IdleRttMs        float64       `json:"idleRttMs"`
	LoadedRttMs      float64       `json:"loadedRttMs"`
	BufferbloatMs    float64       `json:"bufferbloatMs"`
	BytesTransferred int64         `json:"bytesTransferred"`
	DurationSec      float64       `json:"durationSec"`
	Samples          []SpeedSample `json:"samples"`
	Error            string        `json:"error,omitempty"`
	StartedAt        int64         `json:"startedAt"`
	FinishedAt       int64         `json:"finishedAt"`
}

type ProbeConfig struct {
	IntervalSec        int      `json:"intervalSec"`
	Paused             bool     `json:"paused"`
	DemoMode           bool     `json:"demoMode"`
	IncludeColdStandby bool     `json:"includeColdStandby"`
	SSHMeshNodes       []string `json:"sshMeshNodes,omitempty"`
}

type NodeSummaryRef struct {
	ID          string  `json:"id"`
	DisplayName string  `json:"displayName"`
	RttMs       float64 `json:"rttMs"`
	Mode        string  `json:"mode"`
}

type SnapshotSummary struct {
	TotalNodes     int             `json:"totalNodes"`
	OnlineNodes    int             `json:"onlineNodes"`
	DirectLinks    int             `json:"directLinks"`
	DerpLinks      int             `json:"derpLinks"`
	OfflineLinks   int             `json:"offlineLinks"`
	DirectRatioPct float64         `json:"directRatioPct"`
	AvgRttMs       float64         `json:"avgRttMs"`
	AvgLossPct     float64         `json:"avgLossPct"`
	BestNode       *NodeSummaryRef `json:"bestNode,omitempty"`
	WorstNode      *NodeSummaryRef `json:"worstNode,omitempty"`
	LastSpeedMbps  float64         `json:"lastSpeedMbps"`
}

type Snapshot struct {
	GeneratedAt        int64             `json:"generatedAt"`
	TailnetName        string            `json:"tailnetName"`
	SelfID             string            `json:"selfId"`
	DemoMode           bool              `json:"demoMode"`
	TailscaleBin       string            `json:"tailscaleBin"`
	TailscaleAvailable bool              `json:"tailscaleAvailable"`
	Config             ProbeConfig       `json:"config"`
	Nodes              []Node            `json:"nodes"`
	Edges              []EdgeState       `json:"edges"`
	Netcheck           *NetcheckInfo     `json:"netcheck,omitempty"`
	Events             []PathEvent       `json:"events"`
	Speedtests         []SpeedtestResult `json:"speedtests"`
	Summary            SnapshotSummary   `json:"summary"`
	LastSweepAt        int64             `json:"lastSweepAt,omitempty"`
	SweepRunning       bool              `json:"sweepRunning"`
}
