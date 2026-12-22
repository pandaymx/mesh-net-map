package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
	"github.com/pandaymx/mesh-net-map/internal/probe"
	"github.com/pandaymx/mesh-net-map/internal/speedtest"
	"github.com/pandaymx/mesh-net-map/internal/tailscale"
)

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	tsClient := &tailscale.Client{Bin: ""}
	eng := probe.NewEngine(tsClient, t.TempDir(), model.ProbeConfig{IntervalSec: 10, DemoMode: true})
	runner := speedtest.NewRunner(t.TempDir(), "")
	srv := New(eng, runner, tsClient, nil, false)
	httpSrv := httptest.NewServer(srv.Handler())
	runner.SetSelfBaseURL(httpSrv.URL)
	t.Cleanup(httpSrv.Close)
	return srv, httpSrv
}

func TestHealthAndSnapshotAndReport(t *testing.T) {
	_, httpSrv := newTestServer(t)

	resp, err := http.Get(httpSrv.URL + "/api/health")
	if err != nil {
		t.Fatalf("health failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	resp2, err := http.Get(httpSrv.URL + "/api/snapshot")
	if err != nil {
		t.Fatalf("snapshot failed: %v", err)
	}
	defer resp2.Body.Close()
	var snap model.Snapshot
	if err := json.NewDecoder(resp2.Body).Decode(&snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if len(snap.Nodes) != 10 {
		t.Fatalf("expected 10 nodes, got %d", len(snap.Nodes))
	}

	resp3, err := http.Get(httpSrv.URL + "/api/report.md")
	if err != nil {
		t.Fatalf("report failed: %v", err)
	}
	defer resp3.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp3.Body)
	if !strings.Contains(buf.String(), "Tailscale 私有网状拓扑诊断报告") {
		t.Fatalf("unexpected report header: %s", buf.String()[:80])
	}
}

func TestMeshSweepProdGuardrail(t *testing.T) {
	_, httpSrv := newTestServer(t)

	body := []byte(`{"sourceIds":["node-prod-edge"],"confirmProd":false}`)
	resp, err := http.Post(httpSrv.URL+"/api/probe/mesh-sweep", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("mesh-sweep failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 guardrail for prod node without confirmProd, got %d", resp.StatusCode)
	}

	body2 := []byte(`{"sourceIds":["node-prod-edge"],"confirmProd":true}`)
	resp2, err := http.Post(httpSrv.URL+"/api/probe/mesh-sweep", "application/json", bytes.NewReader(body2))
	if err != nil {
		t.Fatalf("mesh-sweep confirmed failed: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 with confirmProd=true, got %d", resp2.StatusCode)
	}
}

func TestSpeedtestAndSSE(t *testing.T) {
	_, httpSrv := newTestServer(t)

	// Start loopback speedtest
	body := []byte(`{"engine":"loopback","direction":"both","sizeMb":4}`)
	resp, err := http.Post(httpSrv.URL+"/api/speedtest/start", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("speedtest start failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", resp.StatusCode)
	}

	// Verify SSE initial snapshot frame
	client := &http.Client{Timeout: 3 * time.Second}
	sseResp, err := client.Get(httpSrv.URL + "/api/events")
	if err != nil {
		t.Fatalf("sse connect failed: %v", err)
	}
	defer sseResp.Body.Close()
	reader := bufio.NewReader(sseResp.Body)
	line1, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("sse read failed: %v", err)
	}
	if !strings.HasPrefix(line1, "event: snapshot") {
		t.Fatalf("expected event: snapshot, got %q", line1)
	}
}
