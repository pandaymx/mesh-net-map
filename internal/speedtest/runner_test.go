package speedtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
)

func TestSpeedtestLoopbackBoth(t *testing.T) {
	runner := NewRunner(t.TempDir(), "")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/speedtest/stream", runner.HandleStream)
	mux.HandleFunc("POST /api/speedtest/sink", runner.HandleSink)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	runner.SetSelfBaseURL(ts.URL)

	doneCh := make(chan model.SpeedtestResult, 1)
	var mu sync.Mutex
	var progressCount int
	runner.SetEventSink(func(ev string, payload any) {
		if ev == "speedtest_progress" {
			mu.Lock()
			progressCount++
			mu.Unlock()
		}
		if ev == "speedtest_done" {
			doneCh <- payload.(model.SpeedtestResult)
		}
	})

	started, err := runner.Start(context.Background(), StartRequest{
		Engine:    "loopback",
		Direction: "both",
		SizeMB:    4,
		IdleRttMs: 0.5,
	})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if started.ID == "" {
		t.Fatalf("expected non-empty id")
	}

	select {
	case res := <-doneCh:
		if res.Status != "completed" {
			t.Fatalf("expected completed, got %s (%s)", res.Status, res.Error)
		}
		if res.DownloadMbps <= 0 || res.UploadMbps <= 0 {
			t.Fatalf("expected positive throughput, got dl=%.2f ul=%.2f", res.DownloadMbps, res.UploadMbps)
		}
		if res.BytesTransferred != 8<<20 {
			t.Fatalf("expected 8MB transferred, got %d", res.BytesTransferred)
		}
		mu.Lock()
		pc := progressCount
		mu.Unlock()
		if pc == 0 {
			t.Fatalf("expected progress events")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("speedtest timed out")
	}
}

func TestStreamLimitAndSink(t *testing.T) {
	runner := NewRunner("", "")
	req := httptest.NewRequest(http.MethodGet, "/api/speedtest/stream?bytes=1024", nil)
	rec := httptest.NewRecorder()
	runner.HandleStream(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() != 1024 {
		t.Fatalf("expected 200 with 1024 bytes, got %d / %d", rec.Code, rec.Body.Len())
	}
}
