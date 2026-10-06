package share

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/paran01d/agent-stage/internal/client"
	"github.com/paran01d/agent-stage/internal/store"
)

type Ready struct {
	URL   string
	Title string
	Live  bool
}

type Options struct {
	StageURL   string
	StreamID   string
	Every      time.Duration
	Max        int
	ViewerPage string
	Pub        *Publisher
	OnReady    func(Ready)
	OnFlush    func(sent, omitted int)
	OnError    func(error)
}

// Follow publishes the stream once, then — while it is still running — holds
// new output locally and publishes one ntfy message per Every interval.
func Follow(ctx context.Context, opts Options) error {
	if opts.Pub == nil {
		return fmt.Errorf("ntfy publisher is required")
	}
	if opts.Every <= 0 {
		opts.Every = DefaultEvery
	}
	if opts.Max <= 0 {
		opts.Max = InlineLimit
		if len(opts.Pub.Key) > 0 {
			opts.Max = EncryptedPlainLimit
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	events, err := subscribe(ctx, opts.StageURL)
	if err != nil {
		return err
	}
	if err := waitSnapshot(ctx, events); err != nil {
		return err
	}

	c := client.New(opts.StageURL)
	st, err := c.Get(ctx, opts.StreamID)
	if err != nil {
		return err
	}
	content, err := c.Content(ctx, opts.StreamID)
	if err != nil {
		return err
	}

	f := &follower{
		opts:    opts,
		c:       c,
		stream:  *st,
		mode:    ModeOf(st.Kind),
		batch:   NewBatch(ModeOf(st.Kind), opts.Max),
		lastSeq: st.Seq,
	}
	sent, omitted, err := f.publishSnapshot(ctx, content)
	if err != nil {
		return err
	}
	if opts.OnReady != nil {
		opts.OnReady(Ready{
			URL:   readyURL(opts),
			Title: st.Title,
			Live:  st.Status == store.StatusRunning,
		})
	}
	if opts.OnFlush != nil {
		opts.OnFlush(sent, omitted)
	}
	if st.Status != store.StatusRunning {
		return nil
	}
	if f.mode != ModeAppend {
		f.batch.Seed(content)
	}
	return f.loop(ctx, events)
}

type follower struct {
	opts    Options
	c       *client.Client
	stream  store.Stream
	mode    Mode
	batch   *Batch
	lastSeq int64
}

func (f *follower) loop(ctx context.Context, events *eventStream) error {
	ticker := time.NewTicker(f.opts.Every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return f.flushDetached()
		case <-ticker.C:
			if err := f.flush(ctx); err != nil {
				f.report(err)
			}
		case ev, ok := <-events.C:
			if !ok {
				if ctx.Err() != nil {
					return f.flushDetached()
				}
				if events.err != nil {
					return events.err
				}
				return fmt.Errorf("stage event stream closed")
			}
			if ev.StreamID != f.stream.ID {
				continue
			}
			done, err := f.handle(ctx, ev)
			if err != nil {
				return err
			}
			if done {
				return nil
			}
		}
	}
}

func (f *follower) handle(ctx context.Context, ev store.Event) (bool, error) {
	switch ev.Type {
	case store.EventAppend:
		if ev.Seq <= f.lastSeq {
			return false, nil
		}
		f.lastSeq = ev.Seq
		f.batch.Append([]byte(ev.Data))
	case store.EventUpdated:
		// stage run finishes a log with PATCH exit_code, which is an update
		// and does not bump seq. A content replace does bump seq.
		if f.mode == ModeAppend {
			if ev.Stream != nil && ev.Stream.Status != "" && ev.Stream.Status != store.StatusRunning {
				f.noteExit(ev.Stream.ExitCode)
				return true, f.flush(ctx)
			}
			return false, nil
		}
		if ev.Seq <= f.lastSeq {
			return false, nil
		}
		f.lastSeq = ev.Seq
		body, err := f.c.Content(ctx, f.stream.ID)
		if err != nil {
			return false, err
		}
		f.batch.Replace(body)
	case store.EventClosed:
		if f.mode == ModeAppend {
			f.noteExit(ev.ExitCode)
		}
		return true, f.flush(ctx)
	case store.EventDeleted:
		return true, f.flush(ctx)
	}
	return false, nil
}

func readyURL(opts Options) string {
	if opts.ViewerPage != "" && len(opts.Pub.Key) > 0 {
		return Link(opts.ViewerPage, opts.Pub)
	}
	return WebURL(opts.Pub.BaseURL, opts.Pub.Topic)
}

func (f *follower) noteExit(code *int) {
	n := 0
	if code != nil {
		n = *code
	}
	line := fmt.Sprintf("[exited %d]\n", n)
	if size := len(f.batch.buf); size > 0 && f.batch.buf[size-1] != '\n' {
		line = "\n" + line
	}
	f.batch.Append([]byte(line))
}

func (f *follower) publishSnapshot(ctx context.Context, content []byte) (int, int, error) {
	if f.mode == ModeBinary {
		if len(content) == 0 {
			body := []byte("(empty image)\n")
			if err := f.opts.Pub.Publish(ctx, Out{Title: f.stream.Title, Body: body}); err != nil {
				return 0, 0, err
			}
			return len(body), 0, nil
		}
		msg := Out{Title: f.stream.Title, Body: content, Attach: "image"}
		if err := f.opts.Pub.Publish(ctx, msg); err != nil {
			return 0, 0, err
		}
		return len(content), 0, nil
	}
	if f.mode == ModeAppend && f.stream.Status != store.StatusRunning && f.stream.ExitCode != nil {
		content = appendExit(content, *f.stream.ExitCode)
	}
	body, omitted := Tail(content, f.opts.Max)
	if err := f.opts.Pub.Publish(ctx, f.message(body, f.stream.Kind == store.KindMarkdown)); err != nil {
		return 0, 0, err
	}
	return len(body), omitted, nil
}

func (f *follower) flush(ctx context.Context) error {
	body, omitted, ok := f.batch.Pending()
	if !ok {
		return nil
	}
	if err := f.opts.Pub.Publish(ctx, f.message(body, f.stream.Kind == store.KindMarkdown)); err != nil {
		return err
	}
	f.batch.Ack()
	if f.opts.OnFlush != nil {
		f.opts.OnFlush(len(body), omitted)
	}
	return nil
}

func (f *follower) message(body []byte, markdown bool) Out {
	if f.mode == ModeBinary {
		return Out{Title: f.stream.Title, Body: body, Attach: "image"}
	}
	return Out{Title: f.stream.Title, Body: body, Markdown: markdown}
}

func (f *follower) report(err error) {
	if f.opts.OnError != nil && err != nil {
		f.opts.OnError(err)
	}
}

func appendExit(content []byte, code int) []byte {
	if len(content) > 0 && content[len(content)-1] != '\n' {
		content = append(content, '\n')
	}
	return append(content, []byte(fmt.Sprintf("[exited %d]\n", code))...)
}

func (f *follower) flushDetached() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return f.flush(ctx)
}

type eventStream struct {
	C   <-chan store.Event
	err error
}

func subscribe(ctx context.Context, base string) (*eventStream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/v1/events", nil)
	if err != nil {
		return nil, err
	}
	res, err := (&http.Client{Timeout: 0}).Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		res.Body.Close()
		return nil, fmt.Errorf("GET /api/v1/events: %s", bytesTrim(raw))
	}
	ch := make(chan store.Event, 64)
	es := &eventStream{C: ch}
	go func() {
		defer close(ch)
		defer res.Body.Close()
		es.err = readEvents(ctx, res.Body, ch)
	}()
	return es, nil
}

func readEvents(ctx context.Context, r io.Reader, ch chan<- store.Event) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev store.Event
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			continue
		}
		select {
		case ch <- ev:
		case <-ctx.Done():
			return nil
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func waitSnapshot(ctx context.Context, events *eventStream) error {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("stage event stream did not become ready")
		case ev, ok := <-events.C:
			if !ok {
				if events.err != nil {
					return events.err
				}
				return fmt.Errorf("stage event stream closed")
			}
			if ev.Type == store.EventSnapshot {
				return nil
			}
		}
	}
}

func bytesTrim(b []byte) string {
	return strings.TrimSpace(string(b))
}
