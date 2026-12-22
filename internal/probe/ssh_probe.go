package probe

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"

	"github.com/pandaymx/mesh-net-map/internal/model"
	"github.com/pandaymx/mesh-net-map/internal/tailscale"
)

// ValidateIPv4 ensures only valid IPv4 literals are ever interpolated into read-only probe commands.
func ValidateIPv4(ip string) (string, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil || parsed.To4() == nil {
		return "", fmt.Errorf("invalid IPv4 address: %q", ip)
	}
	return parsed.To4().String(), nil
}

// RemoteSSHProbe runs a strictly read-only tailscale ping / icmp ping from a source node to targetIP.
func RemoteSSHProbe(ctx context.Context, src model.Node, targetIP string) (*model.ProbeSample, error) {
	validIP, err := ValidateIPv4(targetIP)
	if err != nil {
		return nil, err
	}
	sshTarget := src.SSHAlias
	if sshTarget == "" {
		sshTarget = src.TailscaleIP
	}
	if sshTarget == "" {
		return nil, fmt.Errorf("no ssh target for node %s", src.ID)
	}

	remoteCmd := fmt.Sprintf("tailscale ping -c 2 --timeout=2s %s 2>&1 || ping -c 3 -i 0.2 -W 1 %s 2>&1", validIP, validIP)
	runCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx,
		"ssh",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=4",
		"-o", "StrictHostKeyChecking=accept-new",
		sshTarget,
		remoteCmd,
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	cmdErr := cmd.Run()
	raw := out.String()

	sample := &model.ProbeSample{
		Timestamp:  time.Now().UnixMilli(),
		Mode:       model.LinkOffline,
		LossPct:    100,
		Provenance: model.ProvenanceLive,
	}

	tsRes := tailscale.ParseTailscalePingOutput(raw, 2)
	if tsRes.Mode != model.LinkOffline {
		sample.Mode = tsRes.Mode
		sample.DerpRegion = tsRes.DerpRegion
		sample.Endpoint = tsRes.Endpoint
		minV, avgV, maxV, jitV := statsFromSlice(tsRes.AllRtts)
		sample.RttMs = round2(avgV)
		sample.MinRttMs = round2(minV)
		sample.MaxRttMs = round2(maxV)
		sample.JitterMs = round2(jitV)
		sample.LossPct = 0
		if tsRes.TotalCount > 0 {
			sample.LossPct = round2(float64(tsRes.LostCount) * 100 / float64(tsRes.TotalCount))
		}
		return sample, nil
	}

	icmpRes := tailscale.ParseICMPOutput(raw)
	if icmpRes.Success {
		sample.Mode = model.LinkDirect
		sample.RttMs = icmpRes.AvgMs
		sample.MinRttMs = icmpRes.MinMs
		sample.MaxRttMs = icmpRes.MaxMs
		sample.JitterMs = icmpRes.JitterMs
		sample.LossPct = icmpRes.LossPct
		return sample, nil
	}

	if cmdErr != nil {
		return sample, fmt.Errorf("ssh probe %s -> %s failed: %w", sshTarget, validIP, cmdErr)
	}
	return sample, nil
}
