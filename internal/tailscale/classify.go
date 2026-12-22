// Package tailscale discovers Tailscale status, parses SSH aliases, and classifies network nodes.
package tailscale

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"

	"github.com/pandaymx/mesh-net-map/internal/model"
)

// LoadSSHConfigAliases parses ~/.ssh/config read-only and maps HostName IP -> first non-wildcard Host alias.
func LoadSSHConfigAliases() map[string]string {
	aliases := map[string]string{}
	home, err := os.UserHomeDir()
	if err != nil {
		return aliases
	}
	f, err := os.Open(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		return aliases
	}
	defer f.Close()

	var currentHosts []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.ToLower(fields[0])
		switch key {
		case "host":
			currentHosts = nil
			for _, h := range fields[1:] {
				if !strings.ContainsAny(h, "*?") {
					currentHosts = append(currentHosts, h)
				}
			}
		case "hostname":
			hostName := fields[1]
			if len(currentHosts) > 0 && hostName != "" {
				if _, exists := aliases[hostName]; !exists {
					aliases[hostName] = currentHosts[0]
				}
			}
		}
	}
	return aliases
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// ClassifyNode maps a Tailscale peer into its semantic role, cluster group, friendly label, and production flag
// using Tailscale ACL tags, hostname conventions, and operating system.
func ClassifyNode(hostname, ip, osName string, tags []string, isSelf bool) (model.NodeRole, model.ClusterGroup, string, string, bool) {
	lowerHost := strings.ToLower(hostname)
	lowerOS := strings.ToLower(osName)
	hasTag := func(target string) bool {
		for _, t := range tags {
			if strings.EqualFold(t, target) {
				return true
			}
		}
		return false
	}

	display := hostname
	if display == "" {
		display = ip
	}
	if isSelf && !strings.Contains(display, "本机") {
		display = display + " (本机)"
	}

	switch {
	case hasTag("tag:standby") || hasTag("tag:cold-standby") || containsAny(lowerHost, "standby", "cold-", "backup", "dr-"):
		return model.RoleColdStandby, model.ClusterEdge, display, "冷备 / 容灾节点", true
	case hasTag("tag:edge") || hasTag("tag:gateway") || hasTag("tag:ingress") || containsAny(lowerHost, "gateway", "ingress", "edge-gw", "proxy"):
		return model.RoleProdEntry, model.ClusterEdge, display, "边缘网关 / 入口", true
	case hasTag("tag:prod") || hasTag("tag:production") || containsAny(lowerHost, "prod-", "-prod", "production"):
		return model.RoleProdCluster, model.ClusterProd, display, "生产集群节点", true
	case hasTag("tag:staging") || hasTag("tag:test") || containsAny(lowerHost, "staging", "test", "qa"):
		return model.RoleTest, model.ClusterDevTest, display, "测试 / 预发节点", false
	case hasTag("tag:dev") || containsAny(lowerHost, "dev-", "-dev", "build", "ci-"):
		return model.RoleDev, model.ClusterDevTest, display, "开发 / 构建节点", false
	}

	switch lowerOS {
	case "windows", "macos", "darwin", "ios", "android":
		return model.RoleWorkstation, model.ClusterWorkstation, display, strings.ToUpper(osName) + " 工作站", false
	default:
		if isSelf {
			return model.RoleWorkstation, model.ClusterWorkstation, display, "本机探测节点", false
		}
		return model.RoleOther, model.ClusterOther, display, "Tailscale 节点", false
	}
}
