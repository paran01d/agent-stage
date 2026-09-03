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

func Bind() string {
	return env("AGENT_STAGE_BIND", DefaultBind)
}

func Port() string {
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
