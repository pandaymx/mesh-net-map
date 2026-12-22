package probe

import (
	"testing"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
	"github.com/pandaymx/mesh-net-map/internal/tailscale"
)

func TestRingBufferCapAndP95(t *testing.T) {
	client := &tailscale.Client{Bin: ""}
	eng := NewEngine(client, "", model.ProbeConfig{IntervalSec: 10, DemoMode: false})
	eng.mu.Lock()
	eng.nodeByID["a"] = model.Node{ID: "a", DisplayName: "A"}
	eng.nodeByID["b"] = model.Node{ID: "b", DisplayName: "B"}
	eng.mu.Unlock()

	for i := 1; i <= 140; i++ {
		eng.recordSample("a", "b", model.ProbeSample{
			Timestamp:  time.Now().UnixMilli() + int64(i*1000),
			RttMs:      float64(i),
			MinRttMs:   float64(i),
			MaxRttMs:   float64(i),
			Mode:       model.LinkDirect,
			Provenance: model.ProvenanceLive,
		}, "", "1.2.3.4:41641", false)
	}

	eng.mu.RLock()
	edge := eng.edges["a->b"]
	eng.mu.RUnlock()
	if len(edge.Samples) != maxSamplesPerEdge {
		t.Fatalf("expected cap %d, got %d", maxSamplesPerEdge, len(edge.Samples))
	}
	if edge.MinRttMs != 21 || edge.MaxRttMs != 140 {
		t.Fatalf("unexpected min/max: %.1f / %.1f", edge.MinRttMs, edge.MaxRttMs)
	}
	if edge.P95RttMs < 130 {
		t.Fatalf("expected P95 >= 130, got %.1f", edge.P95RttMs)
	}
}

func TestPathSwitchAndLossEvents(t *testing.T) {
	client := &tailscale.Client{Bin: ""}
	eng := NewEngine(client, "", model.ProbeConfig{IntervalSec: 10})
	eng.mu.Lock()
	eng.edges = map[string]*model.EdgeState{}
	eng.events = nil
	eng.nodeByID["s"] = model.Node{ID: "s", DisplayName: "Self"}
	eng.nodeByID["t"] = model.Node{ID: "t", DisplayName: "Target"}
	eng.mu.Unlock()

	// Start as DERP
	eng.recordSample("s", "t", model.ProbeSample{Timestamp: 1, RttMs: 120, Mode: model.LinkDERP, Provenance: model.ProvenanceLive}, "hkg", "", false)
	// Upgrade to Direct
	eng.recordSample("s", "t", model.ProbeSample{Timestamp: 2, RttMs: 15, Mode: model.LinkDirect, Provenance: model.ProvenanceLive}, "", "36.1.1.1:41641", true)
	// Fallback to DERP with loss spike
	eng.recordSample("s", "t", model.ProbeSample{Timestamp: 3, RttMs: 95, LossPct: 25, Mode: model.LinkDERP, Provenance: model.ProvenanceLive}, "sfo", "", false)

	eng.mu.RLock()
	events := append([]model.PathEvent(nil), eng.events...)
	eng.mu.RUnlock()

	var sawUpgrade, sawFallback, sawLoss bool
	for _, ev := range events {
		switch ev.Type {
		case "path_upgrade":
			sawUpgrade = true
		case "derp_fallback":
			sawFallback = true
		case "loss_spike":
			sawLoss = true
		}
	}
	if !sawUpgrade || !sawFallback || !sawLoss {
		t.Fatalf("expected upgrade/fallback/loss events, got: %+v", events)
	}
}

func TestDemoModeSnapshot(t *testing.T) {
	eng := NewEngine(&tailscale.Client{}, "", model.ProbeConfig{IntervalSec: 10, DemoMode: true})
	snap := eng.Snapshot()
	if !snap.DemoMode {
		t.Fatalf("expected DemoMode=true")
	}
	if len(snap.Nodes) != 10 {
		t.Fatalf("expected 10 demo nodes, got %d", len(snap.Nodes))
	}
	if snap.Summary.OnlineNodes < 5 || len(snap.Edges) < 10 {
		t.Fatalf("unexpected demo summary: %+v edges=%d", snap.Summary, len(snap.Edges))
	}
	if snap.Netcheck == nil || len(snap.Netcheck.Regions) == 0 {
		t.Fatalf("expected demo netcheck regions")
	}
}
