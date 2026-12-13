package archive

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ObjectName is the Drive file name for one save.
func ObjectName(title, kind, contentType string, when time.Time) string {
	base := cleanTitle(title)
	if base == "" {
		base = cleanTitle(kind)
	}
	if base == "" {
		base = "stream"
	}
	ext := extension(kind, contentType)
	if ext != "" && strings.HasSuffix(strings.ToLower(base), ext) {
		ext = ""
	}
	if when.IsZero() {
		when = time.Now()
	}
	return when.UTC().Format("2006-01-02") + " " + base + ext
}

func cleanTitle(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range strings.TrimSpace(s) {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			r = ' '
		}
		if r < 32 || r == 127 {
			continue
		}
		if unicode.IsSpace(r) {
			if prevSpace {
				continue
			}
			b.WriteByte(' ')
			prevSpace = true
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(out) <= 80 {
		return out
	}
	runes := []rune(out)
	return strings.TrimSpace(string(runes[:80]))
}

func extension(kind, contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch ct {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/svg+xml":
		return ".svg"
	case "image/bmp":
		return ".bmp"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav", "audio/x-wav":
		return ".wav"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4":
		return ".m4a"
	case "audio/flac":
		return ".flac"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "text/markdown":
		return ".md"
	case "text/html":
		return ".html"
	case "application/json":
		return ".json"
	case "text/plain":
		return ".txt"
	}
	switch kind {
	case "image":
		return ".img"
	case "audio":
		return ".audio"
	case "video":
		return ".video"
	case "markdown":
		return ".md"
	case "html":
		return ".html"
	case "json":
		return ".json"
	case "diff":
		return ".diff"
	case "log":
		return ".log"
	default:
		return ".txt"
	}
}
