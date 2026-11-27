package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/paran01d/agent-stage/internal/client"
	"github.com/paran01d/agent-stage/internal/config"
)

type Info struct {
	PID          int       `json:"pid"`
	Addr         string    `json:"addr"`
	URL          string    `json:"url"`
	TailscaleURL string    `json:"tailscale_url,omitempty"`
	StartedAt    time.Time `json:"started_at"`
}

func ReadInfo() (*Info, error) {
	b, err := os.ReadFile(config.DaemonPath())
	if err != nil {
		return nil, err
	}
	var info Info
	if err := json.Unmarshal(b, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func WriteInfo(info Info) error {
	if err := os.MkdirAll(config.Home(), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(config.DaemonPath(), b, 0o644)
}

func Alive(ctx context.Context) (*Info, *client.Health, bool) {
	info, err := ReadInfo()
	url := config.PublicURL()
	if err == nil && info.URL != "" {
		url = info.URL
	}
	h, herr := client.New(url).Health(ctx)
	if herr != nil {
		return info, nil, false
	}
	return info, h, true
}

func Ensure(ctx context.Context) (string, error) {
	if os.Getenv("AGENT_STAGE_URL") != "" {
		url := config.PublicURL()
		if _, err := client.New(url).Health(ctx); err != nil {
			return "", fmt.Errorf("AGENT_STAGE_URL %s is not reachable: %w", url, err)
		}
		return url, nil
	}
	if _, _, ok := Alive(ctx); ok {
		info, _ := ReadInfo()
		if info != nil && info.URL != "" {
			return info.URL, nil
		}
		return config.PublicURL(), nil
	}
	if err := StartBackground(); err != nil {
		return "", err
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, ok := Alive(ctx); ok {
			info, _ := ReadInfo()
			if info != nil && info.URL != "" {
				return info.URL, nil
			}
			return config.PublicURL(), nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("daemon started but did not become healthy; see %s", config.LogPath())
}

func StartBackground() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(config.Home(), 0o755); err != nil {
		return err
	}
	logFile, err := os.OpenFile(config.LogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()

	cmd := exec.Command(exe, "serve", "--background-child")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start daemon: %w", err)
	}
	if err := cmd.Process.Release(); err != nil {
		return err
	}
	return nil
}

func Stop(ctx context.Context) error {
	info, err := ReadInfo()
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no daemon is running")
		}
		return err
	}
	proc, err := os.FindProcess(info.PID)
	if err != nil {
		return err
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		if isESRCH(err) {
			_ = os.Remove(config.DaemonPath())
			return fmt.Errorf("daemon is not running")
		}
		return err
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := proc.Signal(syscall.Signal(0)); err != nil {
			_ = os.Remove(config.DaemonPath())
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	_ = proc.Kill()
	_ = os.Remove(config.DaemonPath())
	return nil
}

func Listen() (net.Listener, error) {
	cfg := net.ListenConfig{}
	return cfg.Listen(context.Background(), "tcp", config.ListenAddr())
}

// ListenAll listens on the local address and, when Tailscale is up, on the
// tailnet address as well. Agents keep using localhost. A laptop on the
// tailnet opens the second address. The tailnet listener is best-effort:
// if it cannot bind, the local listener is still returned.
func ListenAll() (local net.Listener, tailscale net.Listener, ts config.TailscaleEndpoint, err error) {
	local, err = Listen()
	if err != nil {
		return nil, nil, config.TailscaleEndpoint{}, err
	}
	ts = config.Tailscale()
	if ts.IP == "" {
		return local, nil, config.TailscaleEndpoint{}, nil
	}
	cfg := net.ListenConfig{}
	tailscale, err = cfg.Listen(context.Background(), "tcp", net.JoinHostPort(ts.IP, config.Port()))
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailscale listen %s: %v\n", ts.IP, err)
		return local, nil, config.TailscaleEndpoint{}, nil
	}
	return local, tailscale, ts, nil
}

func OpenBrowser(url string) error {
	cmd := exec.Command("xdg-open", url)
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

func StreamURL(base, id string) string {
	return StreamURLSession(base, "", id)
}

func StreamURLSession(base, sessionID, id string) string {
	if sessionID == "" {
		return fmt.Sprintf("%s/#s=%s", base, id)
	}
	return fmt.Sprintf("%s/#g=%s&s=%s", base, sessionID, id)
}

func PidAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

func isESRCH(err error) bool {
	return err == syscall.ESRCH || filepath.Base(err.Error()) == "no such process"
}
