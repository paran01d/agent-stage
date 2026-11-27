package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/paran01d/agent-stage/internal/config"
	"github.com/paran01d/agent-stage/internal/daemon"
)

func cmdCloud(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: stage cloud login|status|logout|url")
		return 2
	}
	switch args[0] {
	case "login":
		return cmdCloudLogin(ctx, args[1:])
	case "status":
		return cmdCloudStatus(ctx)
	case "logout":
		return cmdCloudLogout(ctx)
	case "url":
		return cmdCloudURL()
	default:
		fmt.Fprintf(os.Stderr, "unknown cloud command %q\n", args[0])
		return 2
	}
}

func cmdCloudLogin(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("cloud login", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	rawURL := fs.String("url", "", "cloud board URL")
	token := fs.String("token", "", "agent token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	board := strings.TrimRight(strings.TrimSpace(*rawURL), "/")
	secret := strings.TrimSpace(*token)
	if board == "" || secret == "" {
		fmt.Fprintln(os.Stderr, "usage: stage cloud login --url https://….run.app --token TOKEN")
		return 2
	}
	u, err := url.Parse(board)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		fmt.Fprintln(os.Stderr, "url must be an http(s) origin")
		return 2
	}
	machine := ""
	if prev, err := config.LoadCloud(); err == nil && prev.Machine != "" {
		machine = prev.Machine
	}
	if machine == "" {
		machine = newMachine()
	}
	cfg := config.CloudFile{URL: board, Token: secret, Machine: machine}
	if err := config.SaveCloud(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, _, ok := daemon.Alive(ctx); ok {
		if err := postCloud(ctx, http.MethodPost, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "saved, but the running daemon did not pick it up: %v\n", err)
			return 1
		}
	}
	fmt.Printf("linked %s as %s\n", cfg.URL, cfg.Machine)
	return 0
}

func cmdCloudStatus(ctx context.Context) int {
	cfg, err := config.LoadCloud()
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Println("not linked")
			return 1
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, _, ok := daemon.Alive(ctx); !ok {
		fmt.Printf("linked %s as %s (daemon down)\n", cfg.URL, cfg.Machine)
		return 0
	}
	raw, err := callCloud(ctx, http.MethodGet, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "linked %s, daemon: %v\n", cfg.URL, err)
		return 1
	}
	var st struct {
		Linked    bool   `json:"linked"`
		URL       string `json:"url"`
		Machine   string `json:"machine"`
		Connected bool   `json:"connected"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	state := "connecting"
	if st.Connected {
		state = "connected"
	} else if st.Error != "" {
		state = st.Error
	}
	fmt.Printf("%s  %s  %s\n", state, st.URL, st.Machine)
	return 0
}

func cmdCloudLogout(ctx context.Context) int {
	if err := config.DeleteCloud(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, _, ok := daemon.Alive(ctx); ok {
		if err := postCloud(ctx, http.MethodDelete, config.CloudFile{}); err != nil {
			fmt.Fprintf(os.Stderr, "removed local config, daemon: %v\n", err)
			return 1
		}
	}
	fmt.Println("unlinked")
	return 0
}

func cmdCloudURL() int {
	cfg, err := config.LoadCloud()
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintln(os.Stderr, "not linked")
			return 1
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(cfg.URL)
	return 0
}

func postCloud(ctx context.Context, method string, cfg config.CloudFile) error {
	var body []byte
	if method == http.MethodPost {
		var err error
		body, err = json.Marshal(cfg)
		if err != nil {
			return err
		}
	}
	_, err := callCloud(ctx, method, body)
	return err
}

func callCloud(ctx context.Context, method string, body []byte) ([]byte, error) {
	info, err := daemon.ReadInfo()
	if err != nil {
		return nil, err
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(info.URL, "/")+"/api/v1/cloud", rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s", bytes.TrimSpace(raw))
	}
	return raw, nil
}

func newMachine() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "computer"
	}
	host = strings.TrimSpace(host)
	if i := strings.IndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	var b [3]byte
	_, _ = rand.Read(b[:])
	return host + "-" + hex.EncodeToString(b[:])
}
