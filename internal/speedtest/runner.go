// Package speedtest implements bounded bandwidth measurement between mesh-net-map peers.
package speedtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
	"github.com/pandaymx/mesh-net-map/internal/probe"
	"github.com/pandaymx/mesh-net-map/internal/tailscale"
)

const (
	defaultSizeMB = 16
	maxSizeBytes  = 128 << 20 // 128 MB
	chunkSize     = 64 << 10  // 64 KB
	maxHistory    = 50
)

type EventSink func(eventType string, payload any)

type StartRequest struct {
	TargetID    string `json:"targetId"`
	TargetName  string `json:"targetName"`
	TargetIP    string `json:"targetIP"`
	SSHAlias    string `json:"sshAlias"`
	Engine      string `json:"engine"`    // loopback | agent_http | http_url | ssh_pipe
	Direction   string `json:"direction"` // both | download | upload
	SizeMB      int    `json:"sizeMb"`
	AgentPort   int    `json:"agentPort"`
	HTTPURL     string `json:"httpUrl"`
	LinkMode    string `json:"linkMode"`
	DerpRegion  string `json:"derpRegion"`
	IdleRttMs   float64 `json:"idleRttMs"`
	ConfirmProd bool   `json:"confirmProd"`
}

type Runner struct {
	mu          sync.RWMutex
	dataDir     string
	selfBaseURL string
	sink        EventSink
	history     []model.SpeedtestResult
	activeID    string
	activeCancel context.CancelFunc
	patternBuf  []byte
	seq         int64
}

func NewRunner(dataDir string, selfBaseURL string) *Runner {
	buf := make([]byte, chunkSize)
	rng := rand.New(rand.NewSource(42))
	rng.Read(buf)
	r := &Runner{
		dataDir:     dataDir,
		selfBaseURL: strings.TrimRight(selfBaseURL, "/"),
		history:     []model.SpeedtestResult{},
		patternBuf:  buf,
	}
	r.loadHistory()
	return r
}

func (r *Runner) SetEventSink(fn EventSink) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sink = fn
}

func (r *Runner) SetSelfBaseURL(u string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.selfBaseURL = strings.TrimRight(u, "/")
}

func (r *Runner) emit(evType string, payload any) {
	r.mu.RLock()
	fn := r.sink
	r.mu.RUnlock()
	if fn != nil {
		fn(evType, payload)
	}
}

// HandleStream serves deterministic pseudorandom bytes for download throughput measurement.
func (r *Runner) HandleStream(w http.ResponseWriter, req *http.Request) {
	total := int64(defaultSizeMB) << 20
	if raw := req.URL.Query().Get("bytes"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			total = n
		}
	}
	if total > maxSizeBytes {
		total = maxSizeBytes
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(total, 10))
	w.WriteHeader(http.StatusOK)

	var sent int64
	for sent < total {
		if req.Context().Err() != nil {
			return
		}
		remain := total - sent
		n := int64(len(r.patternBuf))
		if remain < n {
			n = remain
		}
		written, err := w.Write(r.patternBuf[:n])
		if err != nil {
			return
		}
		sent += int64(written)
	}
}

// HandleSink drains uploaded bytes and reports server-side throughput.
func (r *Runner) HandleSink(w http.ResponseWriter, req *http.Request) {
	start := time.Now()
	n, err := io.Copy(io.Discard, io.LimitReader(req.Body, maxSizeBytes))
	dur := time.Since(start).Seconds()
	if dur <= 0 {
		dur = 0.001
	}
	mbps := float64(n*8) / 1e6 / dur
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"bytes":      n,
		"durationMs": round2(dur * 1000),
		"mbps":       round2(mbps),
	})
}

func (r *Runner) History() []model.SpeedtestResult {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]model.SpeedtestResult, len(r.history))
	copy(out, r.history)
	return out
}

func (r *Runner) Delete(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := -1
	for i, item := range r.history {
		if item.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	r.history = append(r.history[:idx], r.history[idx+1:]...)
	r.saveHistoryLocked()
	return true
}

func (r *Runner) Cancel(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.activeID != "" && (id == "" || r.activeID == id) && r.activeCancel != nil {
		r.activeCancel()
		return true
	}
	return false
}

func (r *Runner) Start(parentCtx context.Context, req StartRequest) (*model.SpeedtestResult, error) {
	if req.Engine == "" {
		req.Engine = "loopback"
	}
	if req.Direction == "" {
		req.Direction = "both"
	}
	if req.SizeMB <= 0 {
		req.SizeMB = defaultSizeMB
	}
	if req.SizeMB > 32 && req.Engine == "ssh_pipe" {
		req.SizeMB = 32
	} else if req.SizeMB > 64 {
		req.SizeMB = 64
	}
	if req.AgentPort <= 0 {
		req.AgentPort = 4310
	}
	if req.Engine == "http_url" {
		if _, err := url.ParseRequestURI(req.HTTPURL); err != nil {
			return nil, fmt.Errorf("invalid httpUrl: %w", err)
		}
	}
	if req.Engine == "ssh_pipe" {
		target := req.SSHAlias
		if target == "" {
			if _, err := probe.ValidateIPv4(req.TargetIP); err != nil {
				return nil, err
			}
		}
	}

	r.mu.Lock()
	if r.activeID != "" {
		r.mu.Unlock()
		return nil, fmt.Errorf("another speedtest (%s) is already running", r.activeID)
	}
	r.seq++
	id := fmt.Sprintf("st-%d-%d", time.Now().UnixMilli(), r.seq)
	ctx, cancel := context.WithCancel(parentCtx)
	r.activeID = id
	r.activeCancel = cancel
	r.mu.Unlock()

	started := time.Now().UnixMilli()
	res := &model.SpeedtestResult{
		ID:         id,
		TargetID:   req.TargetID,
		TargetName: req.TargetName,
		TargetIP:   req.TargetIP,
		Engine:     req.Engine,
		Direction:  req.Direction,
		Status:     "running",
		LinkMode:   model.LinkMode(req.LinkMode),
		DerpRegion: req.DerpRegion,
		IdleRttMs:  req.IdleRttMs,
		StartedAt:  started,
		Samples:    []model.SpeedSample{},
	}
	if res.TargetName == "" {
		if req.Engine == "loopback" {
			res.TargetName = "本机回环自测"
		} else {
			res.TargetName = req.TargetIP
		}
	}
	if res.LinkMode == "" {
		res.LinkMode = model.LinkDirect
	}

	go r.run(ctx, req, res)
	return res, nil
}

func (r *Runner) run(ctx context.Context, req StartRequest, res *model.SpeedtestResult) {
	defer func() {
		r.mu.Lock()
		r.activeID = ""
		r.activeCancel = nil
		res.FinishedAt = time.Now().UnixMilli()
		r.history = append([]model.SpeedtestResult{*res}, r.history...)
		if len(r.history) > maxHistory {
			r.history = r.history[:maxHistory]
		}
		r.saveHistoryLocked()
		r.mu.Unlock()
		r.emit("speedtest_done", *res)
	}()

	startTime := time.Now()
	totalBytes := int64(req.SizeMB) << 20

	// Measure baseline idle RTT if not provided and targetIP exists.
	if res.IdleRttMs <= 0 && req.TargetIP != "" && req.Engine != "loopback" {
		if ic, err := tailscale.ICMPPing(ctx, req.TargetIP, 2); err == nil && ic.Success {
			res.IdleRttMs = ic.AvgMs
		}
	}

	// Start background loaded RTT sampler.
	var latestRttBits atomic.Uint64
	var rttSamplesMu sync.Mutex
	var loadedRtts []float64
	pingDone := make(chan struct{})
	pingTarget := req.TargetIP
	if req.Engine == "loopback" || pingTarget == "" {
		pingTarget = "127.0.0.1"
	}
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ic, err := tailscale.ICMPPing(ctx, pingTarget, 1)
				if err == nil && ic.Success {
					latestRttBits.Store(math.Float64bits(ic.AvgMs))
					rttSamplesMu.Lock()
					loadedRtts = append(loadedRtts, ic.AvgMs)
					rttSamplesMu.Unlock()
				}
			}
		}
	}()

	emitProg := func(phase string, pct float64, curMbps float64) {
		rtt := math.Float64frombits(latestRttBits.Load())
		bloat := 0.0
		if rtt > 0 && res.IdleRttMs > 0 {
			bloat = round2(math.Max(0, rtt-res.IdleRttMs))
		}
		p := model.SpeedtestProgress{
			ID:               res.ID,
			TargetID:         res.TargetID,
			TargetName:       res.TargetName,
			TargetIP:         res.TargetIP,
			Engine:           res.Engine,
			Direction:        res.Direction,
			Phase:            phase,
			Status:           "running",
			LinkMode:         res.LinkMode,
			DerpRegion:       res.DerpRegion,
			ProgressPct:      round2(pct),
			CurrentMbps:      round2(curMbps),
			DownloadMbps:     res.DownloadMbps,
			UploadMbps:       res.UploadMbps,
			PeakDownloadMbps: res.PeakDownloadMbps,
			PeakUploadMbps:   res.PeakUploadMbps,
			IdleRttMs:        res.IdleRttMs,
			LoadedRttMs:      round2(rtt),
			BufferbloatMs:    bloat,
			BytesTransferred: res.BytesTransferred,
			DurationSec:      round2(time.Since(startTime).Seconds()),
			Samples:          append([]model.SpeedSample(nil), res.Samples...),
			StartedAt:        res.StartedAt,
		}
		r.emit("speedtest_progress", p)
	}

	doDown := req.Direction == "both" || req.Direction == "download"
	doUp := (req.Direction == "both" || req.Direction == "upload") && req.Engine != "http_url"

	var runErr error
	if doDown {
		emitProg("download", 5, 0)
		var dlBytes int64
		var dlAvg, dlPeak float64
		switch req.Engine {
		case "loopback":
			r.mu.RLock()
			base := r.selfBaseURL
			r.mu.RUnlock()
			dlBytes, dlAvg, dlPeak, runErr = r.httpDownload(ctx, fmt.Sprintf("%s/api/speedtest/stream?bytes=%d", base, totalBytes), totalBytes, startTime, res, doUp, emitProg)
		case "agent_http":
			dlBytes, dlAvg, dlPeak, runErr = r.httpDownload(ctx, fmt.Sprintf("http://%s:%d/api/speedtest/stream?bytes=%d", req.TargetIP, req.AgentPort, totalBytes), totalBytes, startTime, res, doUp, emitProg)
		case "http_url":
			dlBytes, dlAvg, dlPeak, runErr = r.httpDownload(ctx, req.HTTPURL, totalBytes, startTime, res, false, emitProg)
		case "ssh_pipe":
			dlBytes, dlAvg, dlPeak, runErr = r.sshDownload(ctx, req, req.SizeMB, startTime, res, doUp, emitProg)
		default:
			runErr = fmt.Errorf("unsupported engine: %s", req.Engine)
		}
		res.BytesTransferred += dlBytes
		res.DownloadMbps = round2(dlAvg)
		res.PeakDownloadMbps = round2(dlPeak)
	}

	if runErr == nil && doUp && ctx.Err() == nil {
		emitProg("upload", mapBool(doDown, 50, 5), 0)
		var ulBytes int64
		var ulAvg, ulPeak float64
		switch req.Engine {
		case "loopback":
			r.mu.RLock()
			base := r.selfBaseURL
			r.mu.RUnlock()
			ulBytes, ulAvg, ulPeak, runErr = r.httpUpload(ctx, fmt.Sprintf("%s/api/speedtest/sink", base), totalBytes, startTime, res, doDown, emitProg)
		case "agent_http":
			ulBytes, ulAvg, ulPeak, runErr = r.httpUpload(ctx, fmt.Sprintf("http://%s:%d/api/speedtest/sink", req.TargetIP, req.AgentPort), totalBytes, startTime, res, doDown, emitProg)
		case "ssh_pipe":
			ulBytes, ulAvg, ulPeak, runErr = r.sshUpload(ctx, req, req.SizeMB, startTime, res, doDown, emitProg)
		}
		res.BytesTransferred += ulBytes
		res.UploadMbps = round2(ulAvg)
		res.PeakUploadMbps = round2(ulPeak)
	}

	res.DurationSec = round2(time.Since(startTime).Seconds())

	rttSamplesMu.Lock()
	if len(loadedRtts) > 0 {
		var sum float64
		for _, v := range loadedRtts {
			sum += v
		}
		res.LoadedRttMs = round2(sum / float64(len(loadedRtts)))
		if res.IdleRttMs > 0 {
			res.BufferbloatMs = round2(math.Max(0, res.LoadedRttMs-res.IdleRttMs))
		}
	}
	rttSamplesMu.Unlock()

	if ctx.Err() != nil {
		res.Status = "cancelled"
		res.Error = "测速已手动取消"
	} else if runErr != nil {
		res.Status = "failed"
		res.Error = runErr.Error()
	} else {
		res.Status = "completed"
	}
	emitProg("done", 100, 0)
	// Stop ping loop gently after returning by letting caller cancel? Wait only briefly if ctx cancelled.
	_ = pingDone
}

func (r *Runner) httpDownload(
	ctx context.Context,
	targetURL string,
	expectedBytes int64,
	overallStart time.Time,
	res *model.SpeedtestResult,
	hasUpload bool,
	emitProg func(phase string, pct, curMbps float64),
) (int64, float64, float64, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, 0, 0, fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > 0 {
		expectedBytes = resp.ContentLength
	}

	phaseStart := time.Now()
	lastEmit := phaseStart
	var total, winBytes int64
	var peak float64
	buf := make([]byte, chunkSize)

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			total += int64(n)
			winBytes += int64(n)
			now := time.Now()
			if now.Sub(lastEmit) >= 180*time.Millisecond {
				dt := now.Sub(lastEmit).Seconds()
				instMbps := float64(winBytes*8) / 1e6 / dt
				if instMbps > peak {
					peak = instMbps
				}
				res.DownloadMbps = round2(float64(total*8) / 1e6 / math.Max(0.001, now.Sub(phaseStart).Seconds()))
				res.PeakDownloadMbps = round2(peak)
				res.BytesTransferred = total
				res.Samples = append(res.Samples, model.SpeedSample{
					ElapsedSec:   round2(now.Sub(overallStart).Seconds()),
					DownloadMbps: round2(instMbps),
				})
				pct := float64(total) / float64(maxI64(1, expectedBytes)) * mapBool(hasUpload, 50, 95)
				emitProg("download", math.Min(pct, 95), instMbps)
				lastEmit = now
				winBytes = 0
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return total, 0, peak, readErr
		}
	}

	dur := math.Max(0.001, time.Since(phaseStart).Seconds())
	avg := float64(total*8) / 1e6 / dur
	if avg > peak {
		peak = avg
	}
	res.Samples = append(res.Samples, model.SpeedSample{
		ElapsedSec:   round2(time.Since(overallStart).Seconds()),
		DownloadMbps: round2(avg),
	})
	emitProg("download", mapBool(hasUpload, 50, 98), avg)
	return total, avg, peak, nil
}

type countingReader struct {
	remaining int64
	buf       []byte
	sent      atomic.Int64
}

func (cr *countingReader) Read(p []byte) (int, error) {
	if cr.remaining <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > cr.remaining {
		n = int(cr.remaining)
	}
	if n > len(cr.buf) {
		n = len(cr.buf)
	}
	copy(p[:n], cr.buf[:n])
	cr.remaining -= int64(n)
	cr.sent.Add(int64(n))
	return n, nil
}

func (r *Runner) httpUpload(
	ctx context.Context,
	targetURL string,
	totalBytes int64,
	overallStart time.Time,
	res *model.SpeedtestResult,
	hasDownload bool,
	emitProg func(phase string, pct, curMbps float64),
) (int64, float64, float64, error) {
	cr := &countingReader{remaining: totalBytes, buf: r.patternBuf}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, cr)
	if err != nil {
		return 0, 0, 0, err
	}
	httpReq.ContentLength = totalBytes
	httpReq.Header.Set("Content-Type", "application/octet-stream")

	phaseStart := time.Now()
	doneCh := make(chan struct{})
	var peak float64
	var winMu sync.Mutex
	go func() {
		ticker := time.NewTicker(180 * time.Millisecond)
		defer ticker.Stop()
		lastBytes := int64(0)
		lastTime := phaseStart
		for {
			select {
			case <-doneCh:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				now := time.Now()
				cur := cr.sent.Load()
				dt := math.Max(0.001, now.Sub(lastTime).Seconds())
				instMbps := float64((cur-lastBytes)*8) / 1e6 / dt
				winMu.Lock()
				if instMbps > peak {
					peak = instMbps
				}
				res.UploadMbps = round2(float64(cur*8) / 1e6 / math.Max(0.001, now.Sub(phaseStart).Seconds()))
				res.PeakUploadMbps = round2(peak)
				res.Samples = append(res.Samples, model.SpeedSample{
					ElapsedSec: round2(now.Sub(overallStart).Seconds()),
					UploadMbps: round2(instMbps),
				})
				basePct := mapBool(hasDownload, 50, 0)
				span := mapBool(hasDownload, 48, 95)
				pct := basePct + float64(cur)/float64(maxI64(1, totalBytes))*span
				winMu.Unlock()
				emitProg("upload", math.Min(pct, 98), instMbps)
				lastBytes = cur
				lastTime = now
			}
		}
	}()

	client := &http.Client{Timeout: 45 * time.Second}
	resp, err := client.Do(httpReq)
	close(doneCh)
	if err != nil {
		return cr.sent.Load(), 0, peak, fmt.Errorf("upload failed: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 400 {
		return cr.sent.Load(), 0, peak, fmt.Errorf("upload HTTP %d", resp.StatusCode)
	}

	sent := cr.sent.Load()
	dur := math.Max(0.001, time.Since(phaseStart).Seconds())
	avg := float64(sent*8) / 1e6 / dur
	if avg > peak {
		peak = avg
	}
	res.Samples = append(res.Samples, model.SpeedSample{
		ElapsedSec: round2(time.Since(overallStart).Seconds()),
		UploadMbps: round2(avg),
	})
	emitProg("upload", 98, avg)
	return sent, avg, peak, nil
}

func (r *Runner) sshDownload(
	ctx context.Context,
	req StartRequest,
	sizeMB int,
	overallStart time.Time,
	res *model.SpeedtestResult,
	hasUpload bool,
	emitProg func(phase string, pct, curMbps float64),
) (int64, float64, float64, error) {
	sshTarget := req.SSHAlias
	if sshTarget == "" {
		sshTarget = req.TargetIP
	}
	cmd := exec.CommandContext(ctx, "ssh",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=4",
		"-o", "Compression=no",
		"-o", "StrictHostKeyChecking=accept-new",
		sshTarget,
		fmt.Sprintf("dd if=/dev/zero bs=1M count=%d status=none", sizeMB),
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, 0, 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return 0, 0, 0, fmt.Errorf("ssh start failed: %w", err)
	}

	expected := int64(sizeMB) << 20
	phaseStart := time.Now()
	lastEmit := phaseStart
	var total, winBytes int64
	var peak float64
	buf := make([]byte, chunkSize)
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			total += int64(n)
			winBytes += int64(n)
			now := time.Now()
			if now.Sub(lastEmit) >= 200*time.Millisecond {
				dt := now.Sub(lastEmit).Seconds()
				instMbps := float64(winBytes*8) / 1e6 / dt
				if instMbps > peak {
					peak = instMbps
				}
				res.DownloadMbps = round2(float64(total*8) / 1e6 / math.Max(0.001, now.Sub(phaseStart).Seconds()))
				res.PeakDownloadMbps = round2(peak)
				res.Samples = append(res.Samples, model.SpeedSample{
					ElapsedSec:   round2(now.Sub(overallStart).Seconds()),
					DownloadMbps: round2(instMbps),
				})
				emitProg("download", float64(total)/float64(expected)*mapBool(hasUpload, 50, 95), instMbps)
				lastEmit = now
				winBytes = 0
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = cmd.Wait()
			return total, 0, peak, readErr
		}
	}
	if err := cmd.Wait(); err != nil {
		return total, 0, peak, fmt.Errorf("ssh pipe failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	dur := math.Max(0.001, time.Since(phaseStart).Seconds())
	avg := float64(total*8) / 1e6 / dur
	if avg > peak {
		peak = avg
	}
	return total, avg, peak, nil
}

func (r *Runner) sshUpload(
	ctx context.Context,
	req StartRequest,
	sizeMB int,
	overallStart time.Time,
	res *model.SpeedtestResult,
	hasDownload bool,
	emitProg func(phase string, pct, curMbps float64),
) (int64, float64, float64, error) {
	sshTarget := req.SSHAlias
	if sshTarget == "" {
		sshTarget = req.TargetIP
	}
	cmd := exec.CommandContext(ctx, "ssh",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=4",
		"-o", "Compression=no",
		"-o", "StrictHostKeyChecking=accept-new",
		sshTarget,
		"dd of=/dev/null bs=1M status=none",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, 0, 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return 0, 0, 0, fmt.Errorf("ssh upload start failed: %w", err)
	}

	totalBytes := int64(sizeMB) << 20
	phaseStart := time.Now()
	lastEmit := phaseStart
	var sent, winBytes int64
	var peak float64

	for sent < totalBytes {
		if ctx.Err() != nil {
			_ = stdin.Close()
			_ = cmd.Wait()
			return sent, 0, peak, ctx.Err()
		}
		remain := totalBytes - sent
		n := int64(len(r.patternBuf))
		if remain < n {
			n = remain
		}
		written, wErr := stdin.Write(r.patternBuf[:n])
		if wErr != nil {
			_ = stdin.Close()
			_ = cmd.Wait()
			return sent, 0, peak, wErr
		}
		sent += int64(written)
		winBytes += int64(written)
		now := time.Now()
		if now.Sub(lastEmit) >= 200*time.Millisecond {
			dt := now.Sub(lastEmit).Seconds()
			instMbps := float64(winBytes*8) / 1e6 / dt
			if instMbps > peak {
				peak = instMbps
			}
			res.UploadMbps = round2(float64(sent*8) / 1e6 / math.Max(0.001, now.Sub(phaseStart).Seconds()))
			res.PeakUploadMbps = round2(peak)
			res.Samples = append(res.Samples, model.SpeedSample{
				ElapsedSec: round2(now.Sub(overallStart).Seconds()),
				UploadMbps: round2(instMbps),
			})
			basePct := mapBool(hasDownload, 50, 0)
			emitProg("upload", basePct+float64(sent)/float64(totalBytes)*mapBool(hasDownload, 48, 95), instMbps)
			lastEmit = now
			winBytes = 0
		}
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		return sent, 0, peak, fmt.Errorf("ssh upload failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	dur := math.Max(0.001, time.Since(phaseStart).Seconds())
	avg := float64(sent*8) / 1e6 / dur
	if avg > peak {
		peak = avg
	}
	return sent, avg, peak, nil
}

func (r *Runner) loadHistory() {
	if r.dataDir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(r.dataDir, "speedtests.json"))
	if err != nil {
		return
	}
	var list []model.SpeedtestResult
	if err := json.Unmarshal(raw, &list); err == nil {
		r.history = list
	}
}

func (r *Runner) saveHistoryLocked() {
	if r.dataDir == "" {
		return
	}
	if err := os.MkdirAll(r.dataDir, 0o755); err != nil {
		return
	}
	data, err := json.Marshal(r.history)
	if err != nil {
		return
	}
	tmp := filepath.Join(r.dataDir, "speedtests.json.tmp")
	dst := filepath.Join(r.dataDir, "speedtests.json")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, dst)
}

func mapBool(cond bool, t, f float64) float64 {
	if cond {
		return t
	}
	return f
}

func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
