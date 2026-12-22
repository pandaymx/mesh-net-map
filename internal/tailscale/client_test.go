package tailscale

import (
	"testing"

	"github.com/pandaymx/mesh-net-map/internal/model"
)

func TestExtractJSONObjectWithPreamble(t *testing.T) {
	raw := []byte("2026/12/21 19:06:31 tshttpproxy: using proxy \"http://127.0.0.1:7897\"\r\n# Warning: unstable\r\n{\"UDP\":true,\"PreferredDERP\":26}\r\n")
	js, err := extractJSONObject(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(js[:1]) != "{" {
		t.Fatalf("expected JSON start, got %q", string(js))
	}
}

func TestParseNetcheckJSON(t *testing.T) {
	raw := []byte(`tshttpproxy: proxy
# Warning: test
{
  "UDP": true,
  "IPv6": true,
  "IPv4": false,
  "MappingVariesByDestIP": false,
  "UPnP": false,
  "PreferredDERP": 26,
  "RegionLatency": {
    "1": 236096200,
    "26": 171665400,
    "28": 178177500
  }
}`)
	derpByID := map[int]DerpMeta{
		1:  {ID: 1, Code: "nyc", Name: "New York City"},
		26: {ID: 26, Code: "nue", Name: "Nuremberg"},
		28: {ID: 28, Code: "hel", Name: "Helsinki"},
	}
	nc, err := ParseNetcheckJSON(raw, derpByID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !nc.UDP || !nc.IPv6 || nc.IPv4 {
		t.Fatalf("unexpected caps: %+v", nc)
	}
	if nc.PreferredDERPCode != "nue" {
		t.Fatalf("expected nue, got %s", nc.PreferredDERPCode)
	}
	if len(nc.Regions) != 3 || nc.Regions[0].Code != "nue" {
		t.Fatalf("expected sorted regions starting with nue, got %+v", nc.Regions)
	}
}

func TestParseTailscalePingOutput(t *testing.T) {
	cases := []struct {
		name         string
		output       string
		wantMode     model.LinkMode
		wantEndpoint string
		wantDERP     string
		wantUpgrade  bool
		wantRtt      float64
	}{
		{
			name:         "IPv4 direct",
			output:       "pong from prod-edge-1 (100.64.0.30) via 203.0.113.30:41641 in 8ms\n",
			wantMode:     model.LinkDirect,
			wantEndpoint: "203.0.113.30:41641",
			wantRtt:      8,
		},
		{
			name:         "IPv6 direct",
			output:       "pong from dev-server (100.64.0.20) via [2001:db8::20]:41641 in 1.5ms\n",
			wantMode:     model.LinkDirect,
			wantEndpoint: "[2001:db8::20]:41641",
			wantRtt:      1.5,
		},
		{
			name:     "DERP relay",
			output:   "pong from edge-gateway-1 (100.64.0.40) via DERP(hkg) in 64.2ms\n",
			wantMode: model.LinkDERP,
			wantDERP: "hkg",
			wantRtt:  64.2,
		},
		{
			name: "DERP upgraded to Direct",
			output: "pong from peer (100.64.0.21) via DERP(sfo) in 182ms\n" +
				"pong from peer (100.64.0.21) via 198.51.100.21:41641 in 28.4ms\n",
			wantMode:     model.LinkDirect,
			wantEndpoint: "198.51.100.21:41641",
			wantUpgrade:  true,
			wantRtt:      28.4,
		},
		{
			name:     "Timeout offline",
			output:   "ping \"100.64.0.11\" timed out\nping \"100.64.0.11\" timed out\n",
			wantMode: model.LinkOffline,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseTailscalePingOutput(tc.output, 2)
			if got.Mode != tc.wantMode {
				t.Fatalf("mode: got %s want %s", got.Mode, tc.wantMode)
			}
			if tc.wantEndpoint != "" && got.Endpoint != tc.wantEndpoint {
				t.Fatalf("endpoint: got %s want %s", got.Endpoint, tc.wantEndpoint)
			}
			if tc.wantDERP != "" && got.DerpRegion != tc.wantDERP {
				t.Fatalf("derp: got %s want %s", got.DerpRegion, tc.wantDERP)
			}
			if got.UpgradedFromDERP != tc.wantUpgrade {
				t.Fatalf("upgrade: got %v want %v", got.UpgradedFromDERP, tc.wantUpgrade)
			}
			if tc.wantRtt > 0 && got.RttMs != tc.wantRtt {
				t.Fatalf("rtt: got %v want %v", got.RttMs, tc.wantRtt)
			}
		})
	}
}

func TestParseICMPOutput(t *testing.T) {
	normal := `PING 100.64.0.20 (100.64.0.20) 56(84) bytes of data.
4 packets transmitted, 4 received, 0% packet loss, time 602ms
rtt min/avg/max/mdev = 1.210/2.550/4.100/1.050 ms`
	res := ParseICMPOutput(normal)
	if !res.Success || res.LossPct != 0 || res.AvgMs != 2.55 || res.JitterMs != 1.05 {
		t.Fatalf("unexpected icmp result: %+v", res)
	}

	partial := `4 packets transmitted, 3 received, 25% packet loss, time 602ms
rtt min/avg/max/mdev = 10.0/20.0/30.0/8.1 ms`
	res2 := ParseICMPOutput(partial)
	if !res2.Success || res2.LossPct != 25 || res2.MaxMs != 30 {
		t.Fatalf("unexpected partial result: %+v", res2)
	}

	lost := `4 packets transmitted, 0 received, 100% packet loss, time 600ms`
	res3 := ParseICMPOutput(lost)
	if res3.Success || res3.LossPct != 100 {
		t.Fatalf("unexpected lost result: %+v", res3)
	}
}

func TestClassifyNode(t *testing.T) {
	role, cluster, name, _, prod := ClassifyNode("prod-edge-1", "100.64.0.30", "linux", []string{"tag:prod"}, false)
	if role != model.RoleProdCluster || cluster != model.ClusterProd || !prod || name != "prod-edge-1" {
		t.Fatalf("unexpected prod classification: %s %s %s %v", role, cluster, name, prod)
	}
	role2, _, _, _, prod2 := ClassifyNode("dev-server", "100.64.0.20", "linux", nil, false)
	if role2 != model.RoleDev || prod2 {
		t.Fatalf("unexpected dev classification: %s %v", role2, prod2)
	}
	role3, _, _, _, prod3 := ClassifyNode("staging-eu", "100.64.0.21", "linux", []string{"tag:test"}, false)
	if role3 != model.RoleTest || prod3 {
		t.Fatalf("unexpected test classification: %s %v", role3, prod3)
	}
	role4, cluster4, _, _, prod4 := ClassifyNode("edge-gateway-1", "100.64.0.40", "linux", []string{"tag:edge"}, false)
	if role4 != model.RoleProdEntry || cluster4 != model.ClusterEdge || !prod4 {
		t.Fatalf("unexpected edge classification: %s %s %v", role4, cluster4, prod4)
	}
	role5, cluster5, _, _, prod5 := ClassifyNode("standby-dr-1", "100.64.0.41", "linux", []string{"tag:standby"}, false)
	if role5 != model.RoleColdStandby || cluster5 != model.ClusterEdge || !prod5 {
		t.Fatalf("unexpected standby classification: %s %s %v", role5, cluster5, prod5)
	}
}
