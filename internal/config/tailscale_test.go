package config

import "testing"

func TestParseTailscaleStatus(t *testing.T) {
	got := parseTailscaleStatus([]byte(`{
		"Self": {
			"Online": true,
			"DNSName": "grave.tail04eb3.ts.net.",
			"TailscaleIPs": ["100.100.227.94", "fd7a:115c:a1e0::e43a:e362"]
		}
	}`))
	if got.IP != "100.100.227.94" || got.DNSName != "grave.tail04eb3.ts.net" {
		t.Fatalf("got %+v", got)
	}
}

func TestAdvertiseHostUsesIPWhenNameDoesNotResolve(t *testing.T) {
	ts := TailscaleEndpoint{IP: "100.100.227.94", DNSName: "grave.tail04eb3.ts.net"}
	if got := ts.AdvertiseHost(false); got != "100.100.227.94" {
		t.Fatalf("got %s", got)
	}
	if got := ts.AdvertiseHost(true); got != "grave.tail04eb3.ts.net" {
		t.Fatalf("got %s", got)
	}
}

func TestParseTailscaleStatusOffline(t *testing.T) {
	got := parseTailscaleStatus([]byte(`{"Self":{"Online":false,"TailscaleIPs":["100.1.2.3"]}}`))
	if got.IP != "" {
		t.Fatalf("offline machine returned %q", got.IP)
	}
}

func TestTailscaleEnabledRespectsSwitch(t *testing.T) {
	t.Setenv("STAGE_AGENT_TOKEN", "")
	t.Setenv("STAGE_DATA_BUCKET", "")
	t.Setenv("AGENT_STAGE_BIND", "")
	t.Setenv("AGENT_STAGE_TAILSCALE", "0")
	if TailscaleEnabled() {
		t.Fatal("expected tailscale off")
	}
	t.Setenv("AGENT_STAGE_TAILSCALE", "")
	t.Setenv("AGENT_STAGE_BIND", "127.0.0.1")
	if TailscaleEnabled() {
		t.Fatal("explicit bind should keep a single listener")
	}
}
