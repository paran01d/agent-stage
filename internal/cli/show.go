package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/paran01d/agent-stage/internal/daemon"
	"github.com/paran01d/agent-stage/internal/store"
)

func cmdShow(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	title := fs.String("title", "", "stream title")
	kindRaw := fs.String("kind", "", "log|markdown|html|json|image|audio|video|url|text|diff")
	file := fs.String("file", "", "path to load")
	urlFlag := fs.String("url", "", "embed this URL (kind=url)")
	open := fs.Bool("open", false, "open this stream in the browser")
	id := fs.String("id", "", "replace content of an existing stream")
	sessionID := fs.String("session", "", "session group (default: GROK_SESSION_ID)")
	sessionTitle := fs.String("session-title", "", "session label")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	c, err := ensureClient(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	kind := store.Kind("")
	if *kindRaw != "" {
		kind, err = parseKindFlag(*kindRaw)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}
	if *urlFlag != "" && kind == "" {
		kind = store.KindURL
	}
	if kind == "" && *file != "" {
		kind = kindFromPath(*file)
	}
	if kind == "" {
		kind = store.KindText
	}
	if *title == "" {
		switch {
		case *file != "":
			*title = filepath.Base(*file)
		case *urlFlag != "":
			*title = *urlFlag
		default:
			*title = string(kind)
		}
	}

	meta := map[string]string{"kind": "show"}
	var body []byte
	ct := ""
	switch kind {
	case store.KindURL:
		if *urlFlag == "" {
			fmt.Fprintln(os.Stderr, "--url is required for kind=url")
			return 2
		}
		meta["url"] = *urlFlag
		body = []byte(*urlFlag)
		ct = "text/plain; charset=utf-8"
	default:
		if *file != "" {
			body, err = os.ReadFile(*file)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			meta["file"] = *file
			ct = contentTypeFor(kind, *file)
		} else {
			limit := int64(store.DefaultMaxBytes)
			if kind.Media() {
				limit = int64(store.DefaultMaxMediaBytes)
			}
			body, err = io.ReadAll(io.LimitReader(os.Stdin, limit+1))
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			if int64(len(body)) > limit {
				fmt.Fprintf(os.Stderr, "content exceeds %d byte limit\n", limit)
				return 1
			}
			ct = contentTypeFor(kind, "")
		}
	}
	if limit := contentLimit(kind); len(body) > limit {
		fmt.Fprintf(os.Stderr, "content exceeds %d byte limit\n", limit)
		return 1
	}

	streamID := *id
	sess := resolveSession(*sessionID, *sessionTitle)
	if streamID == "" {
		req := store.CreateRequest{
			Title:       *title,
			Kind:        kind,
			Status:      store.StatusDone,
			ContentType: ct,
			Meta:        meta,
		}
		applySession(&req, sess)
		st, err := c.Create(ctx, req)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		streamID = st.ID
		sess.ID = st.SessionID
	}
	if _, err := c.SetContent(ctx, streamID, body, ct); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintln(os.Stderr, streamLink(ctx, c, sess.ID, streamID))
	reveal(ctx, daemon.StreamURLSession(c.BaseURL, sess.ID, streamID), streamID, sess.ID, *open)
	return 0
}

func kindFromPath(path string) store.Kind {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return store.KindMarkdown
	case ".html", ".htm":
		return store.KindHTML
	case ".json":
		return store.KindJSON
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp":
		return store.KindImage
	case ".mp3", ".wav", ".ogg", ".m4a", ".flac":
		return store.KindAudio
	case ".mp4", ".webm":
		return store.KindVideo
	case ".diff", ".patch":
		return store.KindDiff
	case ".log", ".out", ".txt":
		return store.KindText
	default:
		return store.KindText
	}
}

func contentTypeFor(kind store.Kind, path string) string {
	if path != "" {
		if t := mimeFromPath(path); t != "" {
			return t
		}
	}
	switch kind {
	case store.KindHTML:
		return "text/html; charset=utf-8"
	case store.KindJSON:
		return "application/json"
	case store.KindMarkdown:
		return "text/markdown; charset=utf-8"
	case store.KindImage:
		return "application/octet-stream"
	case store.KindAudio:
		return "audio/mpeg"
	case store.KindVideo:
		return "video/mp4"
	default:
		return "text/plain; charset=utf-8"
	}
}

func mimeFromPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".json":
		return "application/json"
	case ".md", ".markdown":
		return "text/markdown; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".bmp":
		return "image/bmp"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	default:
		return ""
	}
}

func contentLimit(kind store.Kind) int {
	if kind.Media() {
		return store.DefaultMaxMediaBytes
	}
	return store.DefaultMaxBytes
}
