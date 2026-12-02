package config

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
)

// TailscaleEnabled reports whether the local daemon should also listen on
// this machine's Tailscale address. Cloud Run ignores it. An explicit
// AGENT_STAGE_BIND wins, and AGENT_STAGE_TAILSCALE=0 turns it off.
func TailscaleEnabled() bool {
	if Cloud() {
		return false
	}
	if os.Getenv("AGENT_STAGE_BIND") != "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("AGENT_STAGE_TAILSCALE"))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

// TailscaleEndpoint is the tailnet address of this machine.
// DNSName has no trailing dot. IP is empty when Tailscale is not up.
type TailscaleEndpoint struct {
	IP      string
	DNSName string
}

func Tailscale() TailscaleEndpoint {
	if !TailscaleEnabled() {
		return TailscaleEndpoint{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tailscale", "status", "--json")
	out, err := cmd.Output()
	if err != nil {
		return TailscaleEndpoint{}
	}
	return parseTailscaleStatus(out)
}

func parseTailscaleStatus(raw []byte) TailscaleEndpoint {
	var body struct {
		Self struct {
			Online       bool     `json:"Online"`
			DNSName      string   `json:"DNSName"`
			TailscaleIPs []string `json:"TailscaleIPs"`
		} `json:"Self"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || !body.Self.Online {
		return TailscaleEndpoint{}
	}
	var ip string
	for _, candidate := range body.Self.TailscaleIPs {
		parsed := net.ParseIP(candidate)
		if parsed != nil && parsed.To4() != nil {
			ip = parsed.String()
			break
		}
	}
	name := strings.TrimSuffix(strings.TrimSpace(body.Self.DNSName), ".")
	if ip == "" {
		return TailscaleEndpoint{}
	}
	return TailscaleEndpoint{IP: ip, DNSName: name}
}

// AdvertiseHost is the host a browser on another computer can open.
// The MagicDNS name is used only when it actually resolves. Tailscale
// status still reports a DNSName when MagicDNS is disabled tailnet-wide,
// and that name does not resolve.
func (ts TailscaleEndpoint) AdvertiseHost(nameResolves bool) string {
	if ts.IP == "" {
		return ""
	}
	if nameResolves && ts.DNSName != "" {
		return ts.DNSName
	}
	return ts.IP
}
