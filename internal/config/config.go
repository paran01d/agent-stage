package config

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultBind = "127.0.0.1"
	DefaultPort = "9847"
	AppName     = "agent-stage"
)

func Home() string {
	if h := os.Getenv("AGENT_STAGE_HOME"); h != "" {
		return h
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), AppName)
	}
	return filepath.Join(home, ".agent-stage")
}

func ListenAddr() string {
	return Bind() + ":" + Port()
}

// Cloud reports whether this process is the shared board (Cloud Run).
// Both variables are set by the deploy; either one alone stays in local mode.
func Cloud() bool {
	return os.Getenv("STAGE_AGENT_TOKEN") != "" && os.Getenv("STAGE_DATA_BUCKET") != ""
}

func AgentToken() string {
	return os.Getenv("STAGE_AGENT_TOKEN")
}

func DataBucket() string {
	return os.Getenv("STAGE_DATA_BUCKET")
}

// StagePublicURL is the https origin printed in share links. Empty means
// the request host is used.
func StagePublicURL() string {
	return strings.TrimRight(os.Getenv("STAGE_PUBLIC_URL"), "/")
}

func Bind() string {
	if v := os.Getenv("AGENT_STAGE_BIND"); v != "" {
		return v
	}
	if Cloud() {
		return "0.0.0.0"
	}
	return DefaultBind
}

func Port() string {
	if Cloud() {
		if p := os.Getenv("PORT"); p != "" {
			return p
		}
	}
	return env("AGENT_STAGE_PORT", DefaultPort)
}

func PublicURL() string {
	if u := os.Getenv("AGENT_STAGE_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "http://127.0.0.1:" + Port()
}

func DaemonPath() string {
	return filepath.Join(Home(), "daemon.json")
}

func LogPath() string {
	return filepath.Join(Home(), "server.log")
}

func StreamsDir() string {
	return filepath.Join(Home(), "streams")
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
