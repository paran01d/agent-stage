package share

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const DefaultServer = "https://ntfy.sh"

// DefaultEvery is how long live output is held on the machine before one publish.
// ntfy.sh refills an anonymous caller slowly (a burst of about 60, then one
// request every few seconds) and caps the day, so a live log sends one message
// per window instead of one per line.
const DefaultEvery = 30 * time.Second

var topicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Publisher struct {
	BaseURL string
	Topic   string
	HTTP    *http.Client
	// Key seals every message. Empty means plaintext, used by tests.
	Key []byte
}

type Out struct {
	Title    string
	Body     []byte
	Markdown bool
	Attach   string
}

func NewTopic() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "stg" + hex.EncodeToString(buf[:]), nil
}

func ValidTopic(topic string) error {
	if !topicPattern.MatchString(topic) {
		return fmt.Errorf("ntfy topic %q must be 1-64 characters of letters, digits, '_' or '-'", topic)
	}
	return nil
}

func WebURL(base, topic string) string {
	return strings.TrimRight(base, "/") + "/" + topic
}

func (p *Publisher) Publish(ctx context.Context, msg Out) error {
	if err := ValidTopic(p.Topic); err != nil {
		return err
	}
	if len(p.Key) > 0 {
		wire, err := Seal(p.Key, p.Topic, msg)
		if err != nil {
			return err
		}
		// Title, markdown, and filenames would leak the stream to ntfy.
		msg = Out{Body: wire}
	}
	if len(msg.Body) == 0 {
		return fmt.Errorf("refusing to publish an empty ntfy message")
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = DefaultServer
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/"+p.Topic, bytes.NewReader(msg.Body))
	if err != nil {
		return err
	}
	// min: the topic view still lists the message; phones do not buzz.
	req.Header.Set("Priority", "min")
	req.Header.Set("Tags", "stage")
	if title := asciiHeader(msg.Title); title != "" {
		req.Header.Set("Title", title)
	}
	if msg.Attach != "" {
		req.Header.Set("Filename", asciiHeader(msg.Attach))
		req.Header.Set("Content-Type", "application/octet-stream")
	} else if msg.Markdown {
		req.Header.Set("Markdown", "yes")
		req.Header.Set("Content-Type", "text/markdown; charset=utf-8")
	} else {
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	}
	client := p.HTTP
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode >= 300 {
		return fmt.Errorf("ntfy %s: %s", res.Status, bytes.TrimSpace(raw))
	}
	return nil
}

func asciiHeader(s string) string {
	if s == "" || len(s) > 200 {
		if len(s) > 200 {
			s = s[:200]
		}
	}
	for _, r := range s {
		if r > unicode.MaxASCII || !unicode.IsPrint(r) {
			return ""
		}
	}
	return s
}
