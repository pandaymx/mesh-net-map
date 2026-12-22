package tailscale

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
)

// FallbackDERPNames provides readable names when debug derp-map is unavailable.
var FallbackDERPNames = map[string]string{
	"nyc": "New York City",
	"sfo": "San Francisco",
	"sin": "Singapore",
	"fra": "Frankfurt",
	"syd": "Sydney",
	"blr": "Bengaluru",
	"tok": "Tokyo",
	"lhr": "London",
	"dfw": "Dallas",
	"sea": "Seattle",
	"sao": "São Paulo",
	"ord": "Chicago",
	"den": "Denver",
	"ams": "Amsterdam",
	"jnb": "Johannesburg",
	"mia": "Miami",
	"lax": "Los Angeles",
	"par": "Paris",
	"mad": "Madrid",
	"hkg": "Hong Kong",
	"tor": "Toronto",
	"waw": "Warsaw",
	"dxb": "Dubai",
	"hnl": "Honolulu",
	"nai": "Nairobi",
	"nue": "Nuremberg",
	"hel": "Helsinki",
}

type DerpMeta struct {
	ID   int
	Code string
	Name string
}

type Client struct {
	Bin string
}

func NewClient(override string) *Client {
	return &Client{Bin: DetectBinary(override)}
}

// DetectBinary locates tailscale on Linux or tailscale.exe from WSL2.
func DetectBinary(override string) string {
	candidates := []string{}
	if strings.TrimSpace(override) != "" {
		candidates = append(candidates, strings.TrimSpace(override))
	}
	if envBin := strings.TrimSpace(os.Getenv("TAILSCALE_BIN")); envBin != "" {
		candidates = append(candidates, envBin)
	}
	if found, err := exec.LookPath("tailscale"); err == nil {
		candidates = append(candidates, found)
	}
	candidates = append(candidates,
		"/mnt/c/Program Files/Tailscale/tailscale.exe",
		"/mnt/c/Program Files (x86)/Tailscale/tailscale.exe",
	)
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c
		}
	}
	return ""
}

func (c *Client) Available() bool {
	return c != nil && c.Bin != ""
}

func extractJSONObject(raw []byte) ([]byte, error) {
	normalized := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	idx := bytes.IndexByte(normalized, '{')
	if idx < 0 {
		return nil, errors.New("no JSON object found in command output")
	}
	return normalized[idx:], nil
}

func (c *Client) run(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	if !c.Available() {
		return nil, errors.New("tailscale binary not found")
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, c.Bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	combined := stdout.Bytes()
	if len(combined) == 0 && stderr.Len() > 0 {
		combined = stderr.Bytes()
	}
	if err != nil {
		return combined, fmt.Errorf("tailscale %s failed: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return combined, nil
}

type rawStatus struct {
	MagicDNSSuffix string             `json:"MagicDNSSuffix"`
	Self           rawPeer            `json:"Self"`
	Peer           map[string]rawPeer `json:"Peer"`
}

type rawPeer struct {
	ID            string   `json:"ID"`
	HostName      string   `json:"HostName"`
	DNSName       string   `json:"DNSName"`
	OS            string   `json:"OS"`
	TailscaleIPs  []string `json:"TailscaleIPs"`
	CurAddr       string   `json:"CurAddr"`
	Relay         string   `json:"Relay"`
	Online        bool     `json:"Online"`
	Active        bool     `json:"Active"`
	Tags          []string `json:"Tags"`
	RxBytes       int64    `json:"RxBytes"`
	TxBytes       int64    `json:"TxBytes"`
	LastHandshake string   `json:"LastHandshake"`
	LastSeen      string   `json:"LastSeen"`
}

type StatusResult struct {
	TailnetName string
	SelfID      string
	Nodes       []model.Node
}

func pickIPs(ips []string) (v4 string, v6 string) {
	for _, ip := range ips {
		if strings.Contains(ip, ":") {
			if v6 == "" {
				v6 = ip
			}
		} else {
			if v4 == "" {
				v4 = ip
			}
		}
	}
	return v4, v6
}

func normalizeTime(s string) string {
	if s == "" || strings.HasPrefix(s, "0001-01-01") {
		return ""
	}
	return s
}

func (c *Client) Status(ctx context.Context, derpNames map[string]string, sshAliases map[string]string) (*StatusResult, error) {
	raw, err := c.run(ctx, 8*time.Second, "status", "--json")
	if err != nil {
		return nil, err
	}
	return ParseStatusJSON(raw, derpNames, sshAliases)
}

func ParseStatusJSON(raw []byte, derpNames map[string]string, sshAliases map[string]string) (*StatusResult, error) {
	js, err := extractJSONObject(raw)
	if err != nil {
		return nil, err
	}
	var st rawStatus
	if err := json.Unmarshal(js, &st); err != nil {
		return nil, fmt.Errorf("parse status json: %w", err)
	}

	lookupDERP := func(code string) string {
		if code == "" {
			return ""
		}
		if derpNames != nil {
			if name, ok := derpNames[strings.ToLower(code)]; ok {
				return name
			}
		}
		if name, ok := FallbackDERPNames[strings.ToLower(code)]; ok {
			return name
		}
		return strings.ToUpper(code)
	}

	buildNode := func(p rawPeer, isSelf bool) model.Node {
		ip4, ip6 := pickIPs(p.TailscaleIPs)
		role, cluster, displayName, roleLabel, isProd := ClassifyNode(p.HostName, ip4, p.OS, p.Tags, isSelf)
		alias := ""
		if sshAliases != nil {
			alias = sshAliases[ip4]
		}
		id := p.ID
		if id == "" {
			id = ip4
		}
		online := p.Online
		if isSelf {
			online = true
		}
		return model.Node{
			ID:            id,
			HostName:      p.HostName,
			DisplayName:   displayName,
			DNSName:       strings.TrimSuffix(p.DNSName, "."),
			TailscaleIP:   ip4,
			TailscaleIPv6: ip6,
			OS:            p.OS,
			Online:        online,
			Active:        p.Active,
			IsSelf:        isSelf,
			Role:          role,
			Cluster:       cluster,
			RoleLabel:     roleLabel,
			Tags:          p.Tags,
			CurAddr:       p.CurAddr,
			HomeDERP:      strings.ToLower(p.Relay),
			HomeDERPName:  lookupDERP(p.Relay),
			RxBytes:       p.RxBytes,
			TxBytes:       p.TxBytes,
			LastHandshake: normalizeTime(p.LastHandshake),
			LastSeen:      normalizeTime(p.LastSeen),
			SSHAlias:      alias,
			IsProduction:  isProd,
		}
	}

	selfNode := buildNode(st.Self, true)
	nodes := []model.Node{selfNode}
	for _, p := range st.Peer {
		nodes = append(nodes, buildNode(p, false))
	}

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].IsSelf != nodes[j].IsSelf {
			return nodes[i].IsSelf
		}
		order := map[model.ClusterGroup]int{
			model.ClusterWorkstation: 0,
			model.ClusterDevTest:     1,
			model.ClusterProd:        2,
			model.ClusterEdge:        3,
			model.ClusterOther:       4,
		}
		if order[nodes[i].Cluster] != order[nodes[j].Cluster] {
			return order[nodes[i].Cluster] < order[nodes[j].Cluster]
		}
		return nodes[i].DisplayName < nodes[j].DisplayName
	})

	return &StatusResult{
		TailnetName: st.MagicDNSSuffix,
		SelfID:      selfNode.ID,
		Nodes:       nodes,
	}, nil
}

type rawDerpMap struct {
	Regions map[string]struct {
		RegionID   int    `json:"RegionID"`
		RegionCode string `json:"RegionCode"`
		RegionName string `json:"RegionName"`
	} `json:"Regions"`
}

func (c *Client) DerpMap(ctx context.Context) (map[int]DerpMeta, map[string]string, error) {
	raw, err := c.run(ctx, 8*time.Second, "debug", "derp-map")
	if err != nil {
		return nil, cloneFallback(), err
	}
	return ParseDerpMapJSON(raw)
}

func ParseDerpMapJSON(raw []byte) (map[int]DerpMeta, map[string]string, error) {
	js, err := extractJSONObject(raw)
	if err != nil {
		return nil, cloneFallback(), err
	}
	var dm rawDerpMap
	if err := json.Unmarshal(js, &dm); err != nil {
		return nil, cloneFallback(), err
	}
	byID := make(map[int]DerpMeta, len(dm.Regions))
	byCode := cloneFallback()
	for _, r := range dm.Regions {
		code := strings.ToLower(r.RegionCode)
		byID[r.RegionID] = DerpMeta{ID: r.RegionID, Code: code, Name: r.RegionName}
		if code != "" && r.RegionName != "" {
			byCode[code] = r.RegionName
		}
	}
	return byID, byCode, nil
}

func cloneFallback() map[string]string {
	out := make(map[string]string, len(FallbackDERPNames))
	for k, v := range FallbackDERPNames {
		out[k] = v
	}
	return out
}

type rawNetcheck struct {
	UDP                   bool             `json:"UDP"`
	IPv6                  bool             `json:"IPv6"`
	IPv4                  bool             `json:"IPv4"`
	MappingVariesByDestIP *bool            `json:"MappingVariesByDestIP"`
	UPnP                  bool             `json:"UPnP"`
	PMP                   bool             `json:"PMP"`
	PCP                   bool             `json:"PCP"`
	PreferredDERP         int              `json:"PreferredDERP"`
	RegionLatency         map[string]int64 `json:"RegionLatency"`
}

func (c *Client) Netcheck(ctx context.Context, derpByID map[int]DerpMeta) (*model.NetcheckInfo, error) {
	raw, err := c.run(ctx, 12*time.Second, "netcheck", "--format=json")
	if err != nil {
		return nil, err
	}
	return ParseNetcheckJSON(raw, derpByID)
}

func ParseNetcheckJSON(raw []byte, derpByID map[int]DerpMeta) (*model.NetcheckInfo, error) {
	js, err := extractJSONObject(raw)
	if err != nil {
		return nil, err
	}
	var nc rawNetcheck
	if err := json.Unmarshal(js, &nc); err != nil {
		return nil, fmt.Errorf("parse netcheck json: %w", err)
	}
	regions := make([]model.DerpRegionInfo, 0, len(nc.RegionLatency))
	preferredCode := ""
	for idStr, nanos := range nc.RegionLatency {
		id, err := strconv.Atoi(idStr)
		if err != nil {
			continue
		}
		meta, ok := derpByID[id]
		code := idStr
		name := fmt.Sprintf("DERP #%d", id)
		if ok {
			code = meta.Code
			name = meta.Name
		}
		latMs := -1.0
		if nanos > 0 {
			latMs = float64(nanos) / 1e6
		}
		pref := id == nc.PreferredDERP
		if pref {
			preferredCode = code
		}
		regions = append(regions, model.DerpRegionInfo{
			ID:        id,
			Code:      code,
			Name:      name,
			LatencyMs: round2(latMs),
			Preferred: pref,
		})
	}
	sort.Slice(regions, func(i, j int) bool {
		li, lj := regions[i].LatencyMs, regions[j].LatencyMs
		if li < 0 && lj >= 0 {
			return false
		}
		if lj < 0 && li >= 0 {
			return true
		}
		if li != lj {
			return li < lj
		}
		return regions[i].ID < regions[j].ID
	})
	return &model.NetcheckInfo{
		UpdatedAt:             time.Now().UnixMilli(),
		UDP:                   nc.UDP,
		IPv6:                  nc.IPv6,
		IPv4:                  nc.IPv4,
		MappingVariesByDestIP: nc.MappingVariesByDestIP,
		UPnP:                  nc.UPnP,
		PMP:                   nc.PMP,
		PCP:                   nc.PCP,
		PreferredDERP:         nc.PreferredDERP,
		PreferredDERPCode:     preferredCode,
		Regions:               regions,
	}, nil
}

type TSPingResult struct {
	Mode             model.LinkMode
	DerpRegion       string
	Endpoint         string
	RttMs            float64
	AllRtts          []float64
	UpgradedFromDERP bool
	LostCount        int
	TotalCount       int
}

var (
	rePongDERP   = regexp.MustCompile(`(?i)pong from .+ via DERP\(([^)]+)\) in ([0-9.]+(?:µs|us|ms|s))`)
	rePongDirect = regexp.MustCompile(`(?i)pong from .+ via (\S+) in ([0-9.]+(?:µs|us|ms|s))`)
	reTimeout    = regexp.MustCompile(`(?i)(timed out|no reply|unreachable|peer is offline)`)
)

func parseDurMs(s string) float64 {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasSuffix(s, "µs"):
		v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "µs"), 64)
		return v / 1000.0
	case strings.HasSuffix(s, "us"):
		v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "us"), 64)
		return v / 1000.0
	case strings.HasSuffix(s, "ms"):
		v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "ms"), 64)
		return v
	case strings.HasSuffix(s, "s"):
		v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "s"), 64)
		return v * 1000.0
	default:
		v, _ := strconv.ParseFloat(s, 64)
		return v
	}
}

func (c *Client) TailscalePing(ctx context.Context, targetIP string, count int) (*TSPingResult, error) {
	if count <= 0 {
		count = 2
	}
	timeout := time.Duration(count*4+3) * time.Second
	raw, err := c.run(ctx, timeout, "ping", "-c", strconv.Itoa(count), "--timeout=3s", targetIP)
	parsed := ParseTailscalePingOutput(string(raw), count)
	if parsed.Mode != model.LinkOffline {
		return parsed, nil
	}
	if err != nil {
		return parsed, err
	}
	return parsed, nil
}

// ParseTailscalePingOutput parses stdout from `tailscale ping`.
func ParseTailscalePingOutput(output string, expectedCount int) *TSPingResult {
	res := &TSPingResult{
		Mode: model.LinkOffline,
	}
	sawDERP := false
	sawDirect := false
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := rePongDERP.FindStringSubmatch(line); len(m) == 3 {
			ms := round2(parseDurMs(m[2]))
			res.AllRtts = append(res.AllRtts, ms)
			res.DerpRegion = strings.ToLower(m[1])
			res.RttMs = ms
			sawDERP = true
			if !sawDirect {
				res.Mode = model.LinkDERP
			}
			continue
		}
		if m := rePongDirect.FindStringSubmatch(line); len(m) == 3 {
			ms := round2(parseDurMs(m[2]))
			res.AllRtts = append(res.AllRtts, ms)
			res.Endpoint = m[1]
			res.RttMs = ms
			res.Mode = model.LinkDirect
			sawDirect = true
			if sawDERP {
				res.UpgradedFromDERP = true
			}
			continue
		}
		if reTimeout.MatchString(line) {
			res.LostCount++
		}
	}
	res.TotalCount = len(res.AllRtts) + res.LostCount
	if expectedCount > 0 && res.TotalCount < expectedCount && len(res.AllRtts) == 0 {
		res.TotalCount = expectedCount
		res.LostCount = expectedCount
	}
	return res
}

type ICMPResult struct {
	Success  bool
	LossPct  float64
	MinMs    float64
	AvgMs    float64
	MaxMs    float64
	JitterMs float64
}

var (
	reLoss = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)% packet loss`)
	reRTT  = regexp.MustCompile(`(?:rtt|round-trip) min/avg/max/(?:mdev|stddev) = ([0-9.]+)/([0-9.]+)/([0-9.]+)/([0-9.]+) ms`)
)

func ICMPPing(ctx context.Context, targetIP string, count int) (*ICMPResult, error) {
	if count <= 0 {
		count = 4
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(count+4)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "ping", "-c", strconv.Itoa(count), "-i", "0.2", "-W", "2", targetIP)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	parsed := ParseICMPOutput(out.String())
	if parsed.Success {
		return parsed, nil
	}
	return parsed, err
}

func ParseICMPOutput(output string) *ICMPResult {
	res := &ICMPResult{LossPct: 100}
	if m := reLoss.FindStringSubmatch(output); len(m) == 2 {
		v, err := strconv.ParseFloat(m[1], 64)
		if err == nil {
			res.LossPct = round2(v)
		}
	}
	if m := reRTT.FindStringSubmatch(output); len(m) == 5 {
		res.MinMs = round2(mustFloat(m[1]))
		res.AvgMs = round2(mustFloat(m[2]))
		res.MaxMs = round2(mustFloat(m[3]))
		res.JitterMs = round2(mustFloat(m[4]))
		res.Success = res.LossPct < 100
	}
	return res
}

func mustFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func round2(v float64) float64 {
	if v < 0 {
		return v
	}
	return float64(int(v*100+0.5)) / 100
}
