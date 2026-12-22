// Package server exposes the HTTP API, SSE event stream, and embedded dashboard for mesh-net-map.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
	"github.com/pandaymx/mesh-net-map/internal/probe"
	"github.com/pandaymx/mesh-net-map/internal/speedtest"
	"github.com/pandaymx/mesh-net-map/internal/tailscale"
)

type sseClient struct {
	ch chan []byte
}

type Server struct {
	engine    *probe.Engine
	speedtest *speedtest.Runner
	tsClient  *tailscale.Client
	staticFS  fs.FS
	agentMode bool
	startedAt time.Time

	mu      sync.RWMutex
	clients map[*sseClient]struct{}
}

func New(engine *probe.Engine, runner *speedtest.Runner, tsClient *tailscale.Client, staticFS fs.FS, agentMode bool) *Server {
	s := &Server{
		engine:    engine,
		speedtest: runner,
		tsClient:  tsClient,
		staticFS:  staticFS,
		agentMode: agentMode,
		startedAt: time.Now(),
		clients:   map[*sseClient]struct{}{},
	}
	engine.SetSpeedtestsProvider(runner.History)
	engine.SetEventSink(s.broadcast)
	runner.SetEventSink(s.broadcast)
	return s
}

func (s *Server) broadcast(eventType string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	msg := []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", eventType, string(data)))
	s.mu.RLock()
	defer s.mu.RUnlock()
	for cl := range s.clients {
		select {
		case cl.ch <- msg:
		default:
		}
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/snapshot", s.handleSnapshot)
	mux.HandleFunc("POST /api/probe/now", s.handleProbeNow)
	mux.HandleFunc("POST /api/probe/node/{id}", s.handleProbeNode)
	mux.HandleFunc("POST /api/probe/mesh-sweep", s.handleMeshSweep)
	mux.HandleFunc("POST /api/netcheck", s.handleNetcheck)
	mux.HandleFunc("PUT /api/config", s.handleConfigUpdate)
	mux.HandleFunc("GET /api/agent/probe", s.handleAgentProbe)
	mux.HandleFunc("GET /api/speedtest/stream", s.speedtest.HandleStream)
	mux.HandleFunc("POST /api/speedtest/sink", s.speedtest.HandleSink)
	mux.HandleFunc("POST /api/speedtest/start", s.handleSpeedtestStart)
	mux.HandleFunc("POST /api/speedtest/{id}/cancel", s.handleSpeedtestCancel)
	mux.HandleFunc("GET /api/speedtest/history", s.handleSpeedtestHistory)
	mux.HandleFunc("DELETE /api/speedtest/{id}", s.handleSpeedtestDelete)
	mux.HandleFunc("GET /api/events", s.handleSSE)
	mux.HandleFunc("GET /api/report.md", s.handleReportMD)

	if s.staticFS != nil {
		fileServer := http.FileServer(http.FS(s.staticFS))
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
				return
			}
			clean := strings.TrimPrefix(r.URL.Path, "/")
			if clean == "" {
				clean = "index.html"
			}
			if _, err := fs.Stat(s.staticFS, clean); err != nil {
				r.URL.Path = "/"
			}
			fileServer.ServeHTTP(w, r)
		})
	}
	return corsMiddleware(mux)
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "ok",
		"version":            "1.0.0",
		"tailscaleBin":       s.tsClient.Bin,
		"tailscaleAvailable": s.tsClient.Available(),
		"demoMode":           s.engine.IsDemo(),
		"agentMode":          s.agentMode,
		"uptimeSec":          int(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Snapshot())
}

func (s *Server) handleProbeNow(w http.ResponseWriter, r *http.Request) {
	s.engine.TriggerProbeNow()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "message": "probe triggered"})
}

func (s *Server) handleProbeNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	edge, err := s.engine.ProbeNodeNow(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, edge)
}

type meshSweepReq struct {
	SourceIDs   []string `json:"sourceIds"`
	ConfirmProd bool     `json:"confirmProd"`
}

func (s *Server) handleMeshSweep(w http.ResponseWriter, r *http.Request) {
	var req meshSweepReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.SourceIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sourceIds cannot be empty"})
		return
	}
	for _, id := range req.SourceIDs {
		node, ok := s.engine.GetNode(id)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("unknown node: %s", id)})
			return
		}
		if node.IsProduction && !req.ConfirmProd {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": fmt.Sprintf("节点 %s 为生产节点，执行只读 SSH 网格探测需显式确认 (confirmProd: true)", node.DisplayName),
			})
			return
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		_, _ = s.engine.RunMeshSweep(ctx, req.SourceIDs)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "sources": len(req.SourceIDs)})
}

func (s *Server) handleNetcheck(w http.ResponseWriter, r *http.Request) {
	nc, err := s.engine.RunNetcheckNow(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, nc)
}

func (s *Server) handleConfigUpdate(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	var patch model.ProbeConfig
	var hasInterval, hasPaused, hasDemo, hasCold bool
	if v, ok := raw["intervalSec"]; ok {
		if err := json.Unmarshal(v, &patch.IntervalSec); err == nil {
			hasInterval = true
		}
	}
	if v, ok := raw["paused"]; ok {
		if err := json.Unmarshal(v, &patch.Paused); err == nil {
			hasPaused = true
		}
	}
	if v, ok := raw["demoMode"]; ok {
		if err := json.Unmarshal(v, &patch.DemoMode); err == nil {
			hasDemo = true
		}
	}
	if v, ok := raw["includeColdStandby"]; ok {
		if err := json.Unmarshal(v, &patch.IncludeColdStandby); err == nil {
			hasCold = true
		}
	}
	updated := s.engine.UpdateConfig(patch, hasInterval, hasPaused, hasDemo, hasCold)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAgentProbe(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.URL.Query().Get("target"))
	validIP, err := probe.ValidateIPv4(target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sample := model.ProbeSample{
		Timestamp:  time.Now().UnixMilli(),
		Mode:       model.LinkOffline,
		LossPct:    100,
		Provenance: model.ProvenanceLive,
	}
	if s.tsClient.Available() {
		if tsRes, err := s.tsClient.TailscalePing(r.Context(), validIP, 2); err == nil && tsRes.Mode != model.LinkOffline {
			sample.Mode = tsRes.Mode
			sample.DerpRegion = tsRes.DerpRegion
			sample.Endpoint = tsRes.Endpoint
			sample.RttMs = tsRes.RttMs
			sample.LossPct = 0
		}
	}
	if ic, err := tailscale.ICMPPing(r.Context(), validIP, 3); err == nil && ic.Success {
		sample.RttMs = ic.AvgMs
		sample.MinRttMs = ic.MinMs
		sample.MaxRttMs = ic.MaxMs
		sample.JitterMs = ic.JitterMs
		sample.LossPct = ic.LossPct
		if sample.Mode == model.LinkOffline {
			sample.Mode = model.LinkDirect
		}
	}
	writeJSON(w, http.StatusOK, sample)
}

func (s *Server) handleSpeedtestStart(w http.ResponseWriter, r *http.Request) {
	var req speedtest.StartRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if req.TargetID != "" {
		if node, ok := s.engine.GetNode(req.TargetID); ok {
			if req.TargetName == "" {
				req.TargetName = node.DisplayName
			}
			if req.TargetIP == "" {
				req.TargetIP = node.TailscaleIP
			}
			if req.SSHAlias == "" {
				req.SSHAlias = node.SSHAlias
			}
			if req.Engine == "ssh_pipe" && node.IsProduction && !req.ConfirmProd {
				writeJSON(w, http.StatusBadRequest, map[string]string{
					"error": fmt.Sprintf("目标 %s 为生产节点，SSH 只读内存管道测速需显式确认 (confirmProd: true)", node.DisplayName),
				})
				return
			}
			if edge, ok := s.engine.GetEdgeFromSelf(node.ID); ok {
				if req.LinkMode == "" {
					req.LinkMode = string(edge.Mode)
				}
				if req.DerpRegion == "" {
					req.DerpRegion = edge.DerpRegion
				}
				if req.IdleRttMs <= 0 {
					req.IdleRttMs = edge.RttMs
				}
			}
		}
	}
	res, err := s.speedtest.Start(context.Background(), req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

func (s *Server) handleSpeedtestCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok := s.speedtest.Cancel(id)
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": ok})
}

func (s *Server) handleSpeedtestHistory(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.speedtest.History())
}

func (s *Server) handleSpeedtestDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.speedtest.Delete(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "speedtest not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	cl := &sseClient{ch: make(chan []byte, 32)}
	s.mu.Lock()
	s.clients[cl] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, cl)
		s.mu.Unlock()
	}()

	// Immediately send initial snapshot.
	if snapBytes, err := json.Marshal(s.engine.Snapshot()); err == nil {
		_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", string(snapBytes))
		flusher.Flush()
	}

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-cl.ch:
			_, _ = w.Write(msg)
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleReportMD(w http.ResponseWriter, r *http.Request) {
	snap := s.engine.Snapshot()
	var b strings.Builder
	modeTag := "实测模式"
	if snap.DemoMode {
		modeTag = "演示模式"
	}
	fmt.Fprintf(&b, "# Tailscale 私有网状拓扑诊断报告（%s）\n\n", modeTag)
	fmt.Fprintf(&b, "- **生成时间**：%s\n", time.UnixMilli(snap.GeneratedAt).Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "- **Tailnet**：`%s`\n", snap.TailnetName)
	fmt.Fprintf(&b, "- **节点在线**：%d / %d\n", snap.Summary.OnlineNodes, snap.Summary.TotalNodes)
	fmt.Fprintf(&b, "- **直连 / DERP / 离线链路**：%d / %d / %d（直连率 %.1f%%）\n",
		snap.Summary.DirectLinks, snap.Summary.DerpLinks, snap.Summary.OfflineLinks, snap.Summary.DirectRatioPct)
	fmt.Fprintf(&b, "- **平均 RTT / 平均丢包**：%.2f ms / %.2f%%\n\n", snap.Summary.AvgRttMs, snap.Summary.AvgLossPct)

	b.WriteString("## 1. 节点资产与当前链路状态\n\n")
	b.WriteString("| 节点 | 角色 | Tailscale IP | 在线 | 本机→该节点模式 | Endpoint / DERP | RTT (ms) | 抖动 (ms) | 丢包 |\n")
	b.WriteString("| :--- | :--- | :--- | :---: | :---: | :--- | ---: | ---: | ---: |\n")
	edgeMap := map[string]model.EdgeState{}
	for _, ed := range snap.Edges {
		edgeMap[ed.Key] = ed
	}
	for _, n := range snap.Nodes {
		online := "离线"
		if n.Online {
			online = "在线"
		}
		if n.IsSelf {
			fmt.Fprintf(&b, "| **%s** | %s | `%s` | %s | 本机 | - | - | - | - |\n", n.DisplayName, n.RoleLabel, n.TailscaleIP, online)
			continue
		}
		ed := edgeMap[snap.SelfID+"->"+n.ID]
		pathInfo := ed.Endpoint
		if ed.Mode == model.LinkDERP {
			pathInfo = "DERP(" + strings.ToUpper(ed.DerpRegion) + ")"
		}
		if pathInfo == "" {
			pathInfo = "-"
		}
		fmt.Fprintf(&b, "| %s | %s | `%s` | %s | `%s` | `%s` | %.2f | %.2f | %.1f%% |\n",
			n.DisplayName, n.RoleLabel, n.TailscaleIP, online, ed.Mode, pathInfo, ed.RttMs, ed.JitterMs, ed.LossPct)
	}

	b.WriteString("\n## 2. DERP 中继延迟排行 (Top 10)\n\n")
	if snap.Netcheck != nil && len(snap.Netcheck.Regions) > 0 {
		fmt.Fprintf(&b, "NAT 能力：UDP=`%v` · IPv6=`%v` · IPv4=`%v` · PreferredDERP=`%s`\n\n",
			snap.Netcheck.UDP, snap.Netcheck.IPv6, snap.Netcheck.IPv4, strings.ToUpper(snap.Netcheck.PreferredDERPCode))
		b.WriteString("| 排名 | 代码 | 地区 | 延迟 (ms) |\n| :---: | :--- | :--- | ---: |\n")
		limit := len(snap.Netcheck.Regions)
		if limit > 10 {
			limit = 10
		}
		for i := 0; i < limit; i++ {
			rg := snap.Netcheck.Regions[i]
			mark := ""
			if rg.Preferred {
				mark = " ★"
			}
			fmt.Fprintf(&b, "| %d | `%s`%s | %s | %.1f |\n", i+1, strings.ToUpper(rg.Code), mark, rg.Name, rg.LatencyMs)
		}
	} else {
		b.WriteString("暂无 netcheck 数据。\n")
	}

	b.WriteString("\n## 3. 最近路径切换与异常事件\n\n")
	if len(snap.Events) == 0 {
		b.WriteString("暂无异常事件。\n")
	} else {
		limit := len(snap.Events)
		if limit > 15 {
			limit = 15
		}
		for i := 0; i < limit; i++ {
			ev := snap.Events[i]
			fmt.Fprintf(&b, "- [%s] **%s** · %s\n", time.UnixMilli(ev.Timestamp).Format("15:04:05"), strings.ToUpper(ev.Severity), ev.Message)
		}
	}

	b.WriteString("\n## 4. 历史带宽测速摘要\n\n")
	if len(snap.Speedtests) == 0 {
		b.WriteString("暂无测速记录。\n")
	} else {
		b.WriteString("| 目标 | 引擎 | 路径 | 下行 (Mbps) | 上行 (Mbps) | 空闲→满载 RTT | 状态 |\n")
		b.WriteString("| :--- | :--- | :---: | ---: | ---: | :---: | :---: |\n")
		limit := len(snap.Speedtests)
		if limit > 10 {
			limit = 10
		}
		for i := 0; i < limit; i++ {
			st := snap.Speedtests[i]
			fmt.Fprintf(&b, "| %s | `%s` | `%s` | %.2f | %.2f | %.1f→%.1f ms | `%s` |\n",
				st.TargetName, st.Engine, st.LinkMode, st.DownloadMbps, st.UploadMbps, st.IdleRttMs, st.LoadedRttMs, st.Status)
		}
	}

	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="mesh-net-map-report.md"`)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
