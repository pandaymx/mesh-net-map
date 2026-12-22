// Package probe implements Tailscale discovery, latency probing, SSH mesh collection, and demo simulation.
package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
	"github.com/pandaymx/mesh-net-map/internal/tailscale"
)

const (
	maxSamplesPerEdge = 120
	maxEvents         = 200
	maxWorkers        = 6
)

type EventSink func(eventType string, payload any)

type persistedState struct {
	TailnetName string                      `json:"tailnetName"`
	SelfID      string                      `json:"selfId"`
	Edges       map[string]*model.EdgeState `json:"edges"`
	Events      []model.PathEvent           `json:"events"`
	Config      model.ProbeConfig           `json:"config"`
	LastSweepAt int64                       `json:"lastSweepAt"`
}

type Engine struct {
	mu             sync.RWMutex
	client         *tailscale.Client
	dataDir        string
	sshAliases     map[string]string
	derpByID       map[int]tailscale.DerpMeta
	derpNames      map[string]string
	derpUpdatedAt  time.Time
	netcheck       *model.NetcheckInfo
	tailnetName    string
	selfID         string
	nodes          []model.Node
	nodeByID       map[string]model.Node
	edges          map[string]*model.EdgeState
	events         []model.PathEvent
	config         model.ProbeConfig
	lastSweepAt    int64
	sweepRunning   bool
	eventSeq       int64
	sink           EventSink
	speedtestsFn   func() []model.SpeedtestResult
	rng            *rand.Rand
	demoTick       int
	wakeCh         chan struct{}
	lastPersistAt  time.Time
	onlineSnapshot map[string]bool
	httpClient     *http.Client
}

func NewEngine(client *tailscale.Client, dataDir string, initialCfg model.ProbeConfig) *Engine {
	if initialCfg.IntervalSec < 3 {
		initialCfg.IntervalSec = 10
	}
	e := &Engine{
		client:         client,
		dataDir:        dataDir,
		sshAliases:     tailscale.LoadSSHConfigAliases(),
		derpByID:       map[int]tailscale.DerpMeta{},
		derpNames:      cloneMap(tailscale.FallbackDERPNames),
		nodeByID:       map[string]model.Node{},
		edges:          map[string]*model.EdgeState{},
		events:         []model.PathEvent{},
		config:         initialCfg,
		rng:            rand.New(rand.NewSource(time.Now().UnixNano())),
		wakeCh:         make(chan struct{}, 1),
		onlineSnapshot: map[string]bool{},
		httpClient:     &http.Client{Timeout: 6 * time.Second},
	}
	e.loadState()
	if initialCfg.DemoMode {
		e.config.DemoMode = true
	}
	if e.config.DemoMode || !e.client.Available() {
		if !e.client.Available() && !e.config.DemoMode {
			e.config.DemoMode = true
		}
		e.initDemoState()
	}
	return e
}

func (e *Engine) SetEventSink(fn EventSink) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sink = fn
}

func (e *Engine) SetSpeedtestsProvider(fn func() []model.SpeedtestResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.speedtestsFn = fn
}

func (e *Engine) emit(eventType string, payload any) {
	e.mu.RLock()
	fn := e.sink
	e.mu.RUnlock()
	if fn != nil {
		fn(eventType, payload)
	}
}

func (e *Engine) Run(ctx context.Context) {
	// Perform initial discovery & probe quickly without blocking server startup.
	if e.IsDemo() {
		e.tickDemo()
	} else {
		e.refreshDerpMap(ctx)
		go e.refreshNetcheck(ctx)
		e.ProbeOnce(ctx)
	}

	for {
		e.mu.RLock()
		interval := time.Duration(e.config.IntervalSec) * time.Second
		paused := e.config.Paused
		demo := e.config.DemoMode
		e.mu.RUnlock()
		if interval < 3*time.Second {
			interval = 3 * time.Second
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			e.saveState(true)
			return
		case <-e.wakeCh:
			timer.Stop()
			if !demo {
				e.ProbeOnce(ctx)
			} else {
				e.tickDemo()
			}
		case <-timer.C:
			if paused {
				continue
			}
			if demo {
				e.tickDemo()
			} else {
				if time.Since(e.derpUpdatedAt) > 10*time.Minute {
					e.refreshDerpMap(ctx)
				}
				e.mu.RLock()
				ncOld := e.netcheck == nil || time.Since(time.UnixMilli(e.netcheck.UpdatedAt)) > 60*time.Second
				e.mu.RUnlock()
				if ncOld {
					go e.refreshNetcheck(ctx)
				}
				e.ProbeOnce(ctx)
			}
		}
	}
}

func (e *Engine) TriggerProbeNow() {
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

func (e *Engine) IsDemo() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.config.DemoMode
}

func (e *Engine) UpdateConfig(patch model.ProbeConfig, hasInterval, hasPaused, hasDemo, hasCold bool) model.ProbeConfig {
	e.mu.Lock()
	prevDemo := e.config.DemoMode
	if hasInterval && patch.IntervalSec >= 3 && patch.IntervalSec <= 120 {
		e.config.IntervalSec = patch.IntervalSec
	}
	if hasPaused {
		e.config.Paused = patch.Paused
	}
	if hasCold {
		e.config.IncludeColdStandby = patch.IncludeColdStandby
	}
	if hasDemo {
		if patch.DemoMode || e.client.Available() {
			e.config.DemoMode = patch.DemoMode
		}
	}
	cfg := e.config
	switchedToDemo := !prevDemo && cfg.DemoMode
	switchedToLive := prevDemo && !cfg.DemoMode
	e.mu.Unlock()

	if switchedToDemo {
		e.mu.Lock()
		e.edges = map[string]*model.EdgeState{}
		e.events = []model.PathEvent{}
		e.onlineSnapshot = map[string]bool{}
		e.mu.Unlock()
		e.initDemoState()
		e.emit("snapshot", e.Snapshot())
	} else if switchedToLive {
		e.mu.Lock()
		e.edges = map[string]*model.EdgeState{}
		e.events = []model.PathEvent{}
		e.onlineSnapshot = map[string]bool{}
		e.mu.Unlock()
		e.TriggerProbeNow()
	} else {
		e.saveState(true)
		e.emit("snapshot", e.Snapshot())
	}
	return cfg
}

func (e *Engine) refreshDerpMap(ctx context.Context) {
	byID, byCode, err := e.client.DerpMap(ctx)
	if err != nil {
		return
	}
	e.mu.Lock()
	e.derpByID = byID
	e.derpNames = byCode
	e.derpUpdatedAt = time.Now()
	e.mu.Unlock()
}

func (e *Engine) refreshNetcheck(ctx context.Context) {
	if e.IsDemo() {
		e.mu.Lock()
		e.populateDemoNetcheck()
		nc := e.netcheck
		e.mu.Unlock()
		e.emit("netcheck", nc)
		return
	}
	e.mu.RLock()
	byID := e.derpByID
	e.mu.RUnlock()
	if len(byID) == 0 {
		e.refreshDerpMap(ctx)
		e.mu.RLock()
		byID = e.derpByID
		e.mu.RUnlock()
	}
	nc, err := e.client.Netcheck(ctx, byID)
	if err != nil || nc == nil {
		return
	}
	e.mu.Lock()
	e.netcheck = nc
	e.mu.Unlock()
	e.emit("netcheck", nc)
}

func (e *Engine) RunNetcheckNow(ctx context.Context) (*model.NetcheckInfo, error) {
	if e.IsDemo() {
		e.mu.Lock()
		e.populateDemoNetcheck()
		nc := e.netcheck
		e.mu.Unlock()
		e.emit("netcheck", nc)
		return nc, nil
	}
	e.mu.RLock()
	byID := e.derpByID
	e.mu.RUnlock()
	if len(byID) == 0 {
		e.refreshDerpMap(ctx)
		e.mu.RLock()
		byID = e.derpByID
		e.mu.RUnlock()
	}
	nc, err := e.client.Netcheck(ctx, byID)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.netcheck = nc
	e.mu.Unlock()
	e.emit("netcheck", nc)
	return nc, nil
}

func (e *Engine) ProbeOnce(ctx context.Context) {
	if e.IsDemo() {
		e.tickDemo()
		return
	}
	e.mu.RLock()
	derpNames := cloneMap(e.derpNames)
	aliases := cloneMap(e.sshAliases)
	e.mu.RUnlock()

	st, err := e.client.Status(ctx, derpNames, aliases)
	if err != nil || st == nil {
		return
	}

	e.mu.Lock()
	e.tailnetName = st.TailnetName
	e.selfID = st.SelfID
	prevOnline := cloneBoolMap(e.onlineSnapshot)
	e.nodes = st.Nodes
	e.nodeByID = make(map[string]model.Node, len(st.Nodes))
	newOnline := make(map[string]bool, len(st.Nodes))
	for _, n := range st.Nodes {
		e.nodeByID[n.ID] = n
		newOnline[n.ID] = n.Online
		if len(prevOnline) > 0 {
			if was, ok := prevOnline[n.ID]; ok && was != n.Online {
				if n.Online {
					e.addEventLocked("info", "node_online", st.SelfID, n.ID, fmt.Sprintf("节点 %s (%s) 已上线", n.DisplayName, n.TailscaleIP))
				} else {
					e.addEventLocked("warn", "node_offline", st.SelfID, n.ID, fmt.Sprintf("节点 %s (%s) 已离线", n.DisplayName, n.TailscaleIP))
				}
			}
		}
	}
	e.onlineSnapshot = newOnline
	nodesCopy := append([]model.Node(nil), e.nodes...)
	selfID := e.selfID
	e.mu.Unlock()

	// Bounded concurrent probes from self to all peers.
	sem := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup
	nowMs := time.Now().UnixMilli()

	for _, n := range nodesCopy {
		if n.IsSelf {
			continue
		}
		target := n
		if !target.Online {
			sample := model.ProbeSample{
				Timestamp:  nowMs,
				Mode:       model.LinkOffline,
				LossPct:    100,
				Provenance: model.ProvenanceLive,
			}
			e.recordSample(selfID, target.ID, sample, target.HomeDERP, "", false)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			e.probePairFromSelf(ctx, selfID, target, 2, 4)
		}()
	}
	wg.Wait()

	// Populate DERP-based baseline estimates for unprobed remote-to-remote pairs.
	e.updateDerivedEstimates()
	e.saveState(false)
	e.emit("probe_tick", e.Snapshot())
}

func (e *Engine) ProbeNodeNow(ctx context.Context, nodeID string) (*model.EdgeState, error) {
	if e.IsDemo() {
		e.tickDemo()
		e.mu.RLock()
		defer e.mu.RUnlock()
		edge := e.edges[edgeKey(e.selfID, nodeID)]
		if edge == nil {
			return nil, fmt.Errorf("node %s not found", nodeID)
		}
		cp := cloneEdge(edge)
		return &cp, nil
	}
	e.mu.RLock()
	target, ok := e.nodeByID[nodeID]
	selfID := e.selfID
	e.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("node %s not found", nodeID)
	}
	if target.IsSelf {
		return nil, fmt.Errorf("cannot probe self")
	}
	e.probePairFromSelf(ctx, selfID, target, 4, 6)
	e.saveState(true)
	e.emit("probe_tick", e.Snapshot())

	e.mu.RLock()
	defer e.mu.RUnlock()
	edge := e.edges[edgeKey(selfID, nodeID)]
	if edge == nil {
		return nil, fmt.Errorf("probe produced no result")
	}
	cp := cloneEdge(edge)
	return &cp, nil
}

func (e *Engine) probePairFromSelf(ctx context.Context, selfID string, target model.Node, tsCount, icmpCount int) {
	tsRes, _ := e.client.TailscalePing(ctx, target.TailscaleIP, tsCount)
	icmpRes, _ := tailscale.ICMPPing(ctx, target.TailscaleIP, icmpCount)

	sample := model.ProbeSample{
		Timestamp:  time.Now().UnixMilli(),
		Mode:       model.LinkOffline,
		LossPct:    100,
		Provenance: model.ProvenanceLive,
	}
	derpCode := target.HomeDERP
	endpoint := target.CurAddr
	upgraded := false

	if tsRes != nil && tsRes.Mode != model.LinkOffline {
		sample.Mode = tsRes.Mode
		if tsRes.DerpRegion != "" {
			derpCode = tsRes.DerpRegion
		}
		if tsRes.Endpoint != "" {
			endpoint = tsRes.Endpoint
		}
		sample.DerpRegion = derpCode
		sample.Endpoint = endpoint
		upgraded = tsRes.UpgradedFromDERP
		minV, avgV, maxV, jitV := statsFromSlice(tsRes.AllRtts)
		sample.RttMs = round2(avgV)
		sample.MinRttMs = round2(minV)
		sample.MaxRttMs = round2(maxV)
		sample.JitterMs = round2(jitV)
		sample.LossPct = 0
		if tsRes.TotalCount > 0 {
			sample.LossPct = round2(float64(tsRes.LostCount) * 100 / float64(tsRes.TotalCount))
		}
	} else if target.CurAddr != "" {
		endpoint = target.CurAddr
	}

	if icmpRes != nil && icmpRes.Success {
		sample.RttMs = icmpRes.AvgMs
		sample.MinRttMs = icmpRes.MinMs
		sample.MaxRttMs = icmpRes.MaxMs
		sample.JitterMs = icmpRes.JitterMs
		sample.LossPct = icmpRes.LossPct
		if sample.Mode == model.LinkOffline {
			if endpoint != "" {
				sample.Mode = model.LinkDirect
			} else {
				sample.Mode = model.LinkDERP
			}
		}
		sample.Endpoint = endpoint
		sample.DerpRegion = derpCode
	}

	e.recordSample(selfID, target.ID, sample, derpCode, endpoint, upgraded)

	// Record reverse side estimate only if not yet live-measured by agent/SSH.
	revKey := edgeKey(target.ID, selfID)
	e.mu.Lock()
	existing := e.edges[revKey]
	if existing == nil || existing.Provenance != model.ProvenanceLive {
		est := sample
		est.Provenance = model.ProvenanceDerpEst
		e.recordSampleLocked(target.ID, selfID, est, derpCode, endpoint, false, false)
	}
	e.mu.Unlock()
}

func (e *Engine) RunMeshSweep(ctx context.Context, sourceIDs []string) (int, error) {
	e.mu.Lock()
	if e.sweepRunning {
		e.mu.Unlock()
		return 0, fmt.Errorf("mesh sweep already running")
	}
	e.sweepRunning = true
	nodes := append([]model.Node(nil), e.nodes...)
	nodeByID := make(map[string]model.Node, len(e.nodeByID))
	for k, v := range e.nodeByID {
		nodeByID[k] = v
	}
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.sweepRunning = false
		e.lastSweepAt = time.Now().UnixMilli()
		e.mu.Unlock()
		e.saveState(true)
		e.emit("probe_tick", e.Snapshot())
	}()

	if e.IsDemo() {
		time.Sleep(600 * time.Millisecond)
		count := 0
		for _, sid := range sourceIDs {
			src, ok := nodeByID[sid]
			if !ok || !src.Online {
				continue
			}
			for _, dst := range nodes {
				if dst.ID == src.ID || !dst.Online {
					continue
				}
				sample := e.generateDemoSample(src, dst)
				sample.Provenance = model.ProvenanceLive
				e.recordSample(src.ID, dst.ID, sample, sample.DerpRegion, sample.Endpoint, false)
				count++
			}
		}
		e.mu.Lock()
		e.addEventLocked("info", "mesh_sweep", "", "", fmt.Sprintf("全网只读 SSH 网格探测完成（演示模式），更新 %d 条有向链路", count))
		e.mu.Unlock()
		return count, nil
	}

	measured := 0
	var sweepMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)

	for _, sid := range sourceIDs {
		src, ok := nodeByID[sid]
		if !ok || !src.Online || src.IsSelf {
			continue
		}
		for _, dst := range nodes {
			if dst.ID == src.ID || !dst.Online || dst.TailscaleIP == "" {
				continue
			}
			srcCopy, dstCopy := src, dst
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				sample, err := RemoteSSHProbe(ctx, srcCopy, dstCopy.TailscaleIP)
				if err != nil || sample == nil {
					return
				}
				e.recordSample(srcCopy.ID, dstCopy.ID, *sample, sample.DerpRegion, sample.Endpoint, false)
				sweepMu.Lock()
				measured++
				sweepMu.Unlock()
			}()
		}
	}
	wg.Wait()

	e.mu.Lock()
	e.addEventLocked("info", "mesh_sweep", "", "", fmt.Sprintf("全网只读 SSH 网格探测完成，实测更新 %d 条有向链路", measured))
	e.mu.Unlock()
	return measured, nil
}

func (e *Engine) recordSample(srcID, dstID string, sample model.ProbeSample, derpCode, endpoint string, upgraded bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recordSampleLocked(srcID, dstID, sample, derpCode, endpoint, upgraded, true)
}

func (e *Engine) recordSampleLocked(srcID, dstID string, sample model.ProbeSample, derpCode, endpoint string, upgraded bool, detectAnomalies bool) {
	key := edgeKey(srcID, dstID)
	edge, ok := e.edges[key]
	if !ok {
		edge = &model.EdgeState{
			Key:   key,
			SrcID: srcID,
			DstID: dstID,
		}
		e.edges[key] = edge
	}
	prevMode := edge.Mode
	prevAvg := edge.AvgRttMs

	edge.Mode = sample.Mode
	edge.Provenance = sample.Provenance
	if derpCode != "" {
		edge.DerpRegion = strings.ToLower(derpCode)
		if name, found := e.derpNames[edge.DerpRegion]; found {
			edge.DerpName = name
		} else {
			edge.DerpName = strings.ToUpper(edge.DerpRegion)
		}
	} else if sample.Mode == model.LinkDirect {
		edge.DerpRegion = ""
		edge.DerpName = ""
	}
	if endpoint != "" {
		edge.Endpoint = endpoint
	}
	edge.RttMs = sample.RttMs
	edge.JitterMs = sample.JitterMs
	edge.LossPct = sample.LossPct
	edge.UpgradedFromDERP = upgraded
	edge.LastUpdated = sample.Timestamp

	edge.Samples = append(edge.Samples, sample)
	if len(edge.Samples) > maxSamplesPerEdge {
		edge.Samples = append([]model.ProbeSample(nil), edge.Samples[len(edge.Samples)-maxSamplesPerEdge:]...)
	}

	// Recompute summary stats over valid RTT samples.
	rtts := make([]float64, 0, len(edge.Samples))
	for _, s := range edge.Samples {
		if s.Mode != model.LinkOffline && s.RttMs > 0 {
			rtts = append(rtts, s.RttMs)
		}
	}
	if len(rtts) > 0 {
		minV, avgV, maxV, _ := statsFromSlice(rtts)
		edge.MinRttMs = round2(minV)
		edge.AvgRttMs = round2(avgV)
		edge.MaxRttMs = round2(maxV)
		edge.P95RttMs = round2(percentile(rtts, 95))
	}

	if !detectAnomalies || sample.Provenance != model.ProvenanceLive {
		return
	}

	srcName := e.nodeNameLocked(srcID)
	dstName := e.nodeNameLocked(dstID)

	if prevMode == model.LinkDERP && sample.Mode == model.LinkDirect {
		e.addEventLocked("info", "path_upgrade", srcID, dstID, fmt.Sprintf("路径升级: %s → %s 已从 DERP 中继打洞切换为直连 (%.1fms)", srcName, dstName, sample.RttMs))
	} else if prevMode == model.LinkDirect && sample.Mode == model.LinkDERP {
		e.addEventLocked("warn", "derp_fallback", srcID, dstID, fmt.Sprintf("路径回退: %s → %s 从直连降级为 DERP(%s) 中继 (%.1fms)", srcName, dstName, strings.ToUpper(edge.DerpRegion), sample.RttMs))
	}
	if sample.Mode != model.LinkOffline && sample.LossPct >= 5 {
		sev := "warn"
		if sample.LossPct >= 20 {
			sev = "critical"
		}
		e.addEventLocked(sev, "loss_spike", srcID, dstID, fmt.Sprintf("丢包告警: %s → %s 丢包率 %.1f%%", srcName, dstName, sample.LossPct))
	}
	if sample.Mode != model.LinkOffline && prevAvg > 0 && len(edge.Samples) >= 4 {
		threshold := math.Max(80, prevAvg*2.2)
		if sample.RttMs > threshold {
			e.addEventLocked("warn", "rtt_spike", srcID, dstID, fmt.Sprintf("延迟尖峰: %s → %s 当前 %.1fms (均值 %.1fms)", srcName, dstName, sample.RttMs, prevAvg))
		}
	}
}

func (e *Engine) updateDerivedEstimates() {
	e.mu.Lock()
	defer e.mu.Unlock()
	nowMs := time.Now().UnixMilli()
	derpLatByCode := map[string]float64{}
	if e.netcheck != nil {
		for _, r := range e.netcheck.Regions {
			if r.LatencyMs > 0 {
				derpLatByCode[strings.ToLower(r.Code)] = r.LatencyMs
			}
		}
	}

	for _, src := range e.nodes {
		if src.IsSelf || !src.Online {
			continue
		}
		for _, dst := range e.nodes {
			if dst.IsSelf || dst.ID == src.ID || !dst.Online {
				continue
			}
			key := edgeKey(src.ID, dst.ID)
			if existing, ok := e.edges[key]; ok && existing.Provenance == model.ProvenanceLive {
				continue
			}
			mode := model.LinkEstimated
			rtt := 0.0
			derp := ""
			if src.Cluster == model.ClusterProd && dst.Cluster == model.ClusterProd {
				rtt = 1.2
			} else if (src.Cluster == model.ClusterProd && dst.Role == model.RoleProdEntry) ||
				(dst.Cluster == model.ClusterProd && src.Role == model.RoleProdEntry) {
				rtt = 24.5
			} else if (src.Role == model.RoleDev && dst.Cluster == model.ClusterProd) ||
				(dst.Role == model.RoleDev && src.Cluster == model.ClusterProd) {
				rtt = 28.0
			} else {
				srcToSelf := e.edges[edgeKey(e.selfID, src.ID)]
				dstToSelf := e.edges[edgeKey(e.selfID, dst.ID)]
				if srcToSelf != nil && dstToSelf != nil && srcToSelf.RttMs > 0 && dstToSelf.RttMs > 0 {
					rtt = round2((srcToSelf.RttMs + dstToSelf.RttMs) * 0.72)
					if srcToSelf.Mode == model.LinkDERP || dstToSelf.Mode == model.LinkDERP {
						derp = src.HomeDERP
						if derp == "" {
							derp = dst.HomeDERP
						}
					}
				} else {
					derp = src.HomeDERP
					if lat, ok := derpLatByCode[derp]; ok {
						rtt = round2(lat)
					} else {
						rtt = 110.0
					}
				}
			}
			sample := model.ProbeSample{
				Timestamp:  nowMs,
				RttMs:      round2(rtt),
				MinRttMs:   round2(rtt),
				MaxRttMs:   round2(rtt),
				JitterMs:   0,
				LossPct:    0,
				Mode:       mode,
				DerpRegion: derp,
				Provenance: model.ProvenanceDerpEst,
			}
			e.recordSampleLocked(src.ID, dst.ID, sample, derp, "", false, false)
		}
	}
}

func (e *Engine) addEventLocked(severity, evType, srcID, dstID, msg string) {
	e.eventSeq++
	ev := model.PathEvent{
		ID:        fmt.Sprintf("ev-%d-%d", time.Now().UnixMilli(), e.eventSeq),
		Timestamp: time.Now().UnixMilli(),
		Severity:  severity,
		Type:      evType,
		SrcID:     srcID,
		DstID:     dstID,
		Message:   msg,
	}
	e.events = append([]model.PathEvent{ev}, e.events...)
	if len(e.events) > maxEvents {
		e.events = e.events[:maxEvents]
	}
}

func (e *Engine) nodeNameLocked(id string) string {
	if n, ok := e.nodeByID[id]; ok {
		return n.DisplayName
	}
	return id
}

func (e *Engine) GetNode(id string) (model.Node, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	n, ok := e.nodeByID[id]
	return n, ok
}

func (e *Engine) GetEdgeFromSelf(dstID string) (model.EdgeState, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	edge, ok := e.edges[edgeKey(e.selfID, dstID)]
	if !ok || edge == nil {
		return model.EdgeState{}, false
	}
	return cloneEdge(edge), true
}

func (e *Engine) Snapshot() model.Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()

	nodes := make([]model.Node, len(e.nodes))
	copy(nodes, e.nodes)

	edges := make([]model.EdgeState, 0, len(e.edges))
	for _, ed := range e.edges {
		edges = append(edges, cloneEdge(ed))
	}
	sort.Slice(edges, func(i, j int) bool {
		return edges[i].Key < edges[j].Key
	})

	events := make([]model.PathEvent, len(e.events))
	copy(events, e.events)

	var speedtests []model.SpeedtestResult
	if e.speedtestsFn != nil {
		speedtests = e.speedtestsFn()
	} else {
		speedtests = []model.SpeedtestResult{}
	}

	summary := e.buildSummaryLocked(nodes, edges, speedtests)

	return model.Snapshot{
		GeneratedAt:        time.Now().UnixMilli(),
		TailnetName:        e.tailnetName,
		SelfID:             e.selfID,
		DemoMode:           e.config.DemoMode,
		TailscaleBin:       e.client.Bin,
		TailscaleAvailable: e.client.Available(),
		Config:             e.config,
		Nodes:              nodes,
		Edges:              edges,
		Netcheck:           e.netcheck,
		Events:             events,
		Speedtests:         speedtests,
		Summary:            summary,
		LastSweepAt:        e.lastSweepAt,
		SweepRunning:       e.sweepRunning,
	}
}

func (e *Engine) buildSummaryLocked(nodes []model.Node, edges []model.EdgeState, speedtests []model.SpeedtestResult) model.SnapshotSummary {
	sum := model.SnapshotSummary{TotalNodes: len(nodes)}
	for _, n := range nodes {
		if n.Online {
			sum.OnlineNodes++
		}
	}

	var rttSum, lossSum float64
	var rttCount int
	for _, ed := range edges {
		if ed.SrcID != e.selfID {
			continue
		}
		target := e.nodeByID[ed.DstID]
		if !e.config.IncludeColdStandby && target.Role == model.RoleColdStandby {
			continue
		}
		switch ed.Mode {
		case model.LinkDirect:
			sum.DirectLinks++
		case model.LinkDERP:
			sum.DerpLinks++
		case model.LinkOffline:
			sum.OfflineLinks++
		}
		if ed.Mode != model.LinkOffline && ed.RttMs > 0 {
			rttSum += ed.RttMs
			lossSum += ed.LossPct
			rttCount++
			ref := &model.NodeSummaryRef{
				ID:          target.ID,
				DisplayName: target.DisplayName,
				RttMs:       ed.RttMs,
				Mode:        string(ed.Mode),
			}
			if sum.BestNode == nil || ed.RttMs < sum.BestNode.RttMs {
				sum.BestNode = ref
			}
			if sum.WorstNode == nil || ed.RttMs > sum.WorstNode.RttMs {
				sum.WorstNode = ref
			}
		}
	}

	totalActive := sum.DirectLinks + sum.DerpLinks
	if totalActive > 0 {
		sum.DirectRatioPct = round2(float64(sum.DirectLinks) * 100 / float64(totalActive))
	}
	if rttCount > 0 {
		sum.AvgRttMs = round2(rttSum / float64(rttCount))
		sum.AvgLossPct = round2(lossSum / float64(rttCount))
	}
	for _, st := range speedtests {
		if st.Status == "completed" && st.DownloadMbps > 0 {
			sum.LastSpeedMbps = st.DownloadMbps
			break
		}
	}
	return sum
}

func (e *Engine) saveState(force bool) {
	if e.dataDir == "" {
		return
	}
	e.mu.RLock()
	if !force && time.Since(e.lastPersistAt) < 20*time.Second {
		e.mu.RUnlock()
		return
	}
	if e.config.DemoMode {
		e.mu.RUnlock()
		return
	}
	ps := persistedState{
		TailnetName: e.tailnetName,
		SelfID:      e.selfID,
		Edges:       e.edges,
		Events:      e.events,
		Config:      e.config,
		LastSweepAt: e.lastSweepAt,
	}
	data, err := json.Marshal(ps)
	e.mu.RUnlock()
	if err != nil {
		return
	}
	if err := os.MkdirAll(e.dataDir, 0o755); err != nil {
		return
	}
	tmp := filepath.Join(e.dataDir, "state.json.tmp")
	dst := filepath.Join(e.dataDir, "state.json")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, dst)

	e.mu.Lock()
	e.lastPersistAt = time.Now()
	e.mu.Unlock()
}

func (e *Engine) loadState() {
	if e.dataDir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(e.dataDir, "state.json"))
	if err != nil {
		return
	}
	var ps persistedState
	if err := json.Unmarshal(raw, &ps); err != nil {
		return
	}
	if ps.Edges != nil {
		e.edges = ps.Edges
	}
	if ps.Events != nil {
		e.events = ps.Events
	}
	if ps.Config.IntervalSec >= 3 {
		e.config.IntervalSec = ps.Config.IntervalSec
	}
	e.config.IncludeColdStandby = ps.Config.IncludeColdStandby
	e.lastSweepAt = ps.LastSweepAt
}

// --- Demo Mode Simulator ---

func (e *Engine) initDemoState() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.tailnetName = "demo.tailnet.ts.net"
	e.selfID = "node-laptop"
	e.nodes = []model.Node{
		{ID: "node-laptop", HostName: "dev-laptop", DisplayName: "dev-laptop (本机)", DNSName: "dev-laptop.demo.tailnet.ts.net", TailscaleIP: "100.64.0.10", OS: "macos", Online: true, Active: true, IsSelf: true, Role: model.RoleWorkstation, Cluster: model.ClusterWorkstation, RoleLabel: "MACOS 工作站", HomeDERP: "nue", HomeDERPName: "Nuremberg"},
		{ID: "node-workstation", HostName: "linux-workstation", DisplayName: "linux-workstation", DNSName: "linux-workstation.demo.tailnet.ts.net", TailscaleIP: "100.64.0.11", OS: "linux", Online: false, Role: model.RoleWorkstation, Cluster: model.ClusterWorkstation, RoleLabel: "Linux 工作站", HomeDERP: "nue", HomeDERPName: "Nuremberg"},
		{ID: "node-dev", HostName: "dev-server", DisplayName: "dev-server", DNSName: "dev-server.demo.tailnet.ts.net", TailscaleIP: "100.64.0.20", OS: "linux", Online: true, Active: true, Role: model.RoleDev, Cluster: model.ClusterDevTest, RoleLabel: "开发 / 构建节点", Tags: []string{"tag:dev"}, CurAddr: "[2001:db8::20]:41641", HomeDERP: "sfo", HomeDERPName: "San Francisco", RxBytes: 428_510_000, TxBytes: 312_900_000, SSHAlias: "dev-server"},
		{ID: "node-staging", HostName: "staging-eu", DisplayName: "staging-eu", DNSName: "staging-eu.demo.tailnet.ts.net", TailscaleIP: "100.64.0.21", OS: "linux", Online: true, Active: true, Role: model.RoleTest, Cluster: model.ClusterDevTest, RoleLabel: "测试 / 预发节点", Tags: []string{"tag:test"}, CurAddr: "198.51.100.21:41641", HomeDERP: "sfo", HomeDERPName: "San Francisco", RxBytes: 1_290_000_000, TxBytes: 880_000_000, SSHAlias: "staging-eu"},
		{ID: "node-prod-edge", HostName: "prod-edge-1", DisplayName: "prod-edge-1", DNSName: "prod-edge-1.demo.tailnet.ts.net", TailscaleIP: "100.64.0.30", OS: "linux", Online: true, Active: true, Role: model.RoleProdCluster, Cluster: model.ClusterProd, RoleLabel: "生产集群 · 边缘节点", Tags: []string{"tag:prod"}, CurAddr: "203.0.113.30:41641", HomeDERP: "hkg", HomeDERPName: "Hong Kong", RxBytes: 6_410_000_000, TxBytes: 5_120_000_000, SSHAlias: "prod-edge-1", IsProduction: true},
		{ID: "node-prod-db", HostName: "prod-db-1", DisplayName: "prod-db-1", DNSName: "prod-db-1.demo.tailnet.ts.net", TailscaleIP: "100.64.0.31", OS: "linux", Online: true, Active: true, Role: model.RoleProdCluster, Cluster: model.ClusterProd, RoleLabel: "生产集群 · 数据库", Tags: []string{"tag:prod"}, HomeDERP: "hkg", HomeDERPName: "Hong Kong", RxBytes: 9_120_000_000, TxBytes: 8_400_000_000, SSHAlias: "prod-db-1", IsProduction: true},
		{ID: "node-prod-app", HostName: "prod-app-1", DisplayName: "prod-app-1", DNSName: "prod-app-1.demo.tailnet.ts.net", TailscaleIP: "100.64.0.32", OS: "linux", Online: true, Active: true, Role: model.RoleProdCluster, Cluster: model.ClusterProd, RoleLabel: "生产集群 · 应用节点", Tags: []string{"tag:prod"}, HomeDERP: "hkg", HomeDERPName: "Hong Kong", RxBytes: 7_250_000_000, TxBytes: 6_830_000_000, SSHAlias: "prod-app-1", IsProduction: true},
		{ID: "node-edge-gw", HostName: "edge-gateway-1", DisplayName: "edge-gateway-1", DNSName: "edge-gateway-1.demo.tailnet.ts.net", TailscaleIP: "100.64.0.40", OS: "linux", Online: true, Active: true, Role: model.RoleProdEntry, Cluster: model.ClusterEdge, RoleLabel: "边缘网关 / 入口", Tags: []string{"tag:edge"}, HomeDERP: "hkg", HomeDERPName: "Hong Kong", RxBytes: 3_150_000_000, TxBytes: 2_980_000_000, SSHAlias: "edge-gateway-1", IsProduction: true},
		{ID: "node-standby-1", HostName: "standby-dr-1", DisplayName: "standby-dr-1", DNSName: "standby-dr-1.demo.tailnet.ts.net", TailscaleIP: "100.64.0.41", OS: "linux", Online: false, Role: model.RoleColdStandby, Cluster: model.ClusterEdge, RoleLabel: "冷备 / 容灾节点", Tags: []string{"tag:standby"}, HomeDERP: "nue", HomeDERPName: "Nuremberg", SSHAlias: "standby-dr-1", IsProduction: true},
		{ID: "node-standby-2", HostName: "standby-dr-2", DisplayName: "standby-dr-2", DNSName: "standby-dr-2.demo.tailnet.ts.net", TailscaleIP: "100.64.0.42", OS: "linux", Online: false, Role: model.RoleColdStandby, Cluster: model.ClusterEdge, RoleLabel: "冷备 / 容灾节点", Tags: []string{"tag:standby"}, HomeDERP: "hkg", HomeDERPName: "Hong Kong", IsProduction: true},
	}
	e.nodeByID = make(map[string]model.Node, len(e.nodes))
	for _, n := range e.nodes {
		e.nodeByID[n.ID] = n
	}
	e.populateDemoNetcheck()

	// Seed 16 historical samples so charts look rich immediately.
	baseTS := time.Now().Add(-160 * time.Second).UnixMilli()
	for i := 0; i < 16; i++ {
		ts := baseTS + int64(i*10000)
		for _, src := range e.nodes {
			if !src.Online && !src.IsSelf {
				continue
			}
			for _, dst := range e.nodes {
				if src.ID == dst.ID {
					continue
				}
				if !src.IsSelf && !dst.Online {
					continue
				}
				s := e.generateDemoSampleAt(src, dst, ts, i)
				e.recordSampleLocked(src.ID, dst.ID, s, s.DerpRegion, s.Endpoint, i == 8 && dst.ID == "node-staging", false)
			}
		}
	}
	e.addEventLocked("info", "path_upgrade", "node-laptop", "node-staging", "路径升级: dev-laptop (本机) → staging-eu 已从 DERP(SFO) 打洞为直连 (26.4ms)")
	e.addEventLocked("warn", "derp_fallback", "node-laptop", "node-prod-db", "路径回退: dev-laptop (本机) → prod-db-1 经由 DERP(HKG) 中继 (78.2ms)")
}

func (e *Engine) populateDemoNetcheck() {
	mv := false
	e.netcheck = &model.NetcheckInfo{
		UpdatedAt:             time.Now().UnixMilli(),
		UDP:                   true,
		IPv6:                  true,
		IPv4:                  false,
		MappingVariesByDestIP: &mv,
		UPnP:                  false,
		PMP:                   false,
		PCP:                   false,
		PreferredDERP:         26,
		PreferredDERPCode:     "nue",
		Regions: []model.DerpRegionInfo{
			{ID: 26, Code: "nue", Name: "Nuremberg", LatencyMs: 171.7, Preferred: true},
			{ID: 28, Code: "hel", Name: "Helsinki", LatencyMs: 178.2},
			{ID: 10, Code: "sea", Name: "Seattle", LatencyMs: 183.0},
			{ID: 17, Code: "lax", Name: "Los Angeles", LatencyMs: 184.8},
			{ID: 2, Code: "sfo", Name: "San Francisco", LatencyMs: 188.5},
			{ID: 9, Code: "dfw", Name: "Dallas", LatencyMs: 205.2},
			{ID: 21, Code: "tor", Name: "Toronto", LatencyMs: 220.2},
			{ID: 7, Code: "tok", Name: "Tokyo", LatencyMs: 228.6},
			{ID: 4, Code: "fra", Name: "Frankfurt", LatencyMs: 232.2},
			{ID: 12, Code: "ord", Name: "Chicago", LatencyMs: 233.5},
			{ID: 1, Code: "nyc", Name: "New York City", LatencyMs: 236.1},
			{ID: 20, Code: "hkg", Name: "Hong Kong", LatencyMs: 258.7},
		},
	}
}

func (e *Engine) tickDemo() {
	e.mu.Lock()
	e.demoTick++
	tick := e.demoTick
	now := time.Now().UnixMilli()
	for _, src := range e.nodes {
		if !src.Online {
			continue
		}
		for _, dst := range e.nodes {
			if src.ID == dst.ID {
				continue
			}
			if !src.IsSelf && !dst.Online {
				continue
			}
			s := e.generateDemoSampleAt(src, dst, now, tick+16)
			e.recordSampleLocked(src.ID, dst.ID, s, s.DerpRegion, s.Endpoint, false, src.IsSelf)
		}
	}
	e.mu.Unlock()
	e.emit("probe_tick", e.Snapshot())
}

func (e *Engine) generateDemoSample(src, dst model.Node) model.ProbeSample {
	return e.generateDemoSampleAt(src, dst, time.Now().UnixMilli(), e.demoTick)
}

func (e *Engine) generateDemoSampleAt(src, dst model.Node, ts int64, tick int) model.ProbeSample {
	if !dst.Online {
		return model.ProbeSample{Timestamp: ts, Mode: model.LinkOffline, LossPct: 100, Provenance: model.ProvenanceSim}
	}
	var baseRtt float64
	mode := model.LinkDirect
	derp := ""
	endpoint := dst.CurAddr
	var jitter float64
	loss := 0.0

	if src.Cluster == model.ClusterProd && dst.Cluster == model.ClusterProd {
		baseRtt = 1.1
		jitter = 0.3
	} else if src.IsSelf && dst.ID == "node-dev" {
		baseRtt = 1.8
		jitter = 0.6
	} else if src.IsSelf && dst.ID == "node-prod-edge" {
		baseRtt = 9.5
		jitter = 1.5
	} else if src.IsSelf && dst.ID == "node-staging" {
		baseRtt = 29.0
		jitter = 3.8
		if tick%14 == 6 {
			mode = model.LinkDERP
			derp = "sfo"
			baseRtt = 185.0
			jitter = 18.0
		}
	} else if (src.ID == "node-prod-db" || src.ID == "node-prod-app") && dst.IsSelf || (dst.ID == "node-prod-db" || dst.ID == "node-prod-app") && src.IsSelf {
		mode = model.LinkDERP
		derp = "hkg"
		baseRtt = 76.0
		jitter = 11.2
		if tick%9 == 0 {
			loss = 5.0
		}
	} else if src.Role == model.RoleProdEntry || dst.Role == model.RoleProdEntry {
		mode = model.LinkDERP
		derp = "hkg"
		baseRtt = 68.0
		jitter = 8.5
	} else {
		baseRtt = 28.0
		jitter = 4.2
	}

	wave := math.Sin(float64(tick)/2.4+float64(len(src.ID)+len(dst.ID))) * jitter
	noise := (e.rng.Float64() - 0.5) * jitter * 1.4
	rtt := math.Max(0.4, baseRtt+wave+noise)

	return model.ProbeSample{
		Timestamp:  ts,
		RttMs:      round2(rtt),
		MinRttMs:   round2(math.Max(0.2, rtt-jitter*0.6)),
		MaxRttMs:   round2(rtt + jitter*0.9),
		JitterMs:   round2(math.Max(0.1, jitter*(0.6+e.rng.Float64()*0.7))),
		LossPct:    round2(loss),
		Mode:       mode,
		DerpRegion: derp,
		Endpoint:   endpoint,
		Provenance: model.ProvenanceSim,
	}
}

func edgeKey(srcID, dstID string) string {
	return srcID + "->" + dstID
}

func cloneEdge(e *model.EdgeState) model.EdgeState {
	cp := *e
	if e.Samples != nil {
		cp.Samples = make([]model.ProbeSample, len(e.Samples))
		copy(cp.Samples, e.Samples)
	}
	return cp
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneBoolMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func statsFromSlice(vals []float64) (minV, avgV, maxV, jitterV float64) {
	if len(vals) == 0 {
		return 0, 0, 0, 0
	}
	minV, maxV = vals[0], vals[0]
	var sum float64
	for _, v := range vals {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
		sum += v
	}
	avgV = sum / float64(len(vals))
	var sq float64
	for _, v := range vals {
		d := v - avgV
		sq += d * d
	}
	jitterV = math.Sqrt(sq / float64(len(vals)))
	return minV, avgV, maxV, jitterV
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sorted := make([]float64, len(vals))
	copy(sorted, vals)
	sort.Float64s(sorted)
	idx := int(math.Ceil((p/100)*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
