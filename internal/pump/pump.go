package pump

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/paran01d/agent-stage/internal/client"
	"github.com/paran01d/agent-stage/internal/cloudlink"
	"github.com/paran01d/agent-stage/internal/store"
)

const flushEvery = 200 * time.Millisecond

// Controller runs at most one pump and can be reconfigured while the daemon is up.
type Controller struct {
	local *store.Store

	mu     sync.Mutex
	cancel context.CancelFunc
	pump   *Pump
	link   cloudlink.Link
}

func NewController(local *store.Store) *Controller {
	return &Controller{local: local}
}

func (c *Controller) Configure(ctx context.Context, link cloudlink.Link) {
	c.Stop()
	if link.URL == "" || link.Token == "" {
		return
	}
	parent := ctx
	if parent == nil {
		parent = context.Background()
	}
	runCtx, cancel := context.WithCancel(parent)
	p := newPump(c.local, link)
	c.mu.Lock()
	c.cancel = cancel
	c.pump = p
	c.link = link
	c.mu.Unlock()
	go p.Run(runCtx)
}

func (c *Controller) Stop() {
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.pump = nil
	c.link = cloudlink.Link{}
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *Controller) Status() cloudlink.Status {
	c.mu.Lock()
	link := c.link
	p := c.pump
	c.mu.Unlock()
	if link.URL == "" || p == nil {
		return cloudlink.Status{}
	}
	return p.Status(link)
}

func (c *Controller) Sync(ctx context.Context, id string) error {
	c.mu.Lock()
	p := c.pump
	c.mu.Unlock()
	if p == nil {
		return errors.New("run stage cloud login")
	}
	return p.Sync(ctx, id)
}

func (c *Controller) endpoint() (string, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link.URL == "" || c.link.Token == "" {
		return "", "", false
	}
	return c.link.URL, c.link.Token, true
}

type remoteState struct {
	n   int
	sum [32]byte
	ok  bool
}

// Pump copies the local store onto the cloud board.
type Pump struct {
	local   *store.Store
	client  *client.Client
	machine string

	mu     sync.Mutex
	flight sync.Mutex
	dirty  map[string]bool
	remote map[string]remoteState
	err    string
	ok     bool
}

func newPump(local *store.Store, link cloudlink.Link) *Pump {
	c := client.New(link.URL)
	c.Token = link.Token
	c.HTTP = &http.Client{Timeout: 60 * time.Second}
	return &Pump{
		local:   local,
		client:  c,
		machine: link.Machine,
		dirty:   map[string]bool{},
		remote:  map[string]remoteState{},
	}
}

func (p *Pump) Run(ctx context.Context) {
	backoff := flushEvery
	for ctx.Err() == nil {
		err := p.follow(ctx)
		if ctx.Err() != nil {
			return
		}
		p.setErr(err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (p *Pump) follow(ctx context.Context) error {
	id, events := p.local.Subscribe(1024)
	defer p.local.Unsubscribe(id)
	tick := time.NewTicker(flushEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-events:
			if !ok {
				return errors.New("local event stream closed")
			}
			p.note(ev)
		case <-tick.C:
			if err := p.flush(ctx); err != nil {
				return err
			}
			p.setOK()
		}
	}
}

func (p *Pump) note(ev store.Event) {
	switch ev.Type {
	case store.EventFocus:
		return
	case store.EventSnapshot:
		p.mu.Lock()
		for _, st := range ev.Streams {
			p.dirty[st.ID] = false
		}
		p.mu.Unlock()
	case store.EventDeleted:
		if ev.StreamID != "" {
			p.mu.Lock()
			p.dirty[ev.StreamID] = true
			p.mu.Unlock()
		}
	case store.EventSession:
		for _, st := range p.local.List() {
			if st.SessionID == ev.SessionID {
				p.mu.Lock()
				if _, ok := p.dirty[st.ID]; !ok {
					p.dirty[st.ID] = false
				}
				p.mu.Unlock()
			}
		}
	default:
		id := ev.StreamID
		if id == "" && ev.Stream != nil {
			id = ev.Stream.ID
		}
		if id == "" {
			return
		}
		p.mu.Lock()
		if _, ok := p.dirty[id]; !ok {
			p.dirty[id] = false
		}
		p.mu.Unlock()
	}
}

func (p *Pump) flush(ctx context.Context) error {
	p.flight.Lock()
	defer p.flight.Unlock()
	p.mu.Lock()
	ids := make([]string, 0, len(p.dirty))
	deleted := map[string]bool{}
	for id, del := range p.dirty {
		ids = append(ids, id)
		deleted[id] = del
		delete(p.dirty, id)
	}
	p.mu.Unlock()
	for i, id := range ids {
		if err := p.push(ctx, id, deleted[id]); err != nil {
			p.mu.Lock()
			for _, rest := range ids[i:] {
				if _, exists := p.dirty[rest]; !exists {
					p.dirty[rest] = deleted[rest]
				}
			}
			p.mu.Unlock()
			return err
		}
	}
	return nil
}

// Sync pushes one stream now. Share calls this so the link is not minted against a missing stream.
func (p *Pump) Sync(ctx context.Context, id string) error {
	p.flight.Lock()
	defer p.flight.Unlock()
	p.mu.Lock()
	deleted := p.dirty[id]
	delete(p.dirty, id)
	p.mu.Unlock()
	if err := p.push(ctx, id, deleted); err != nil {
		p.mu.Lock()
		if _, exists := p.dirty[id]; !exists {
			p.dirty[id] = deleted
		}
		p.mu.Unlock()
		return err
	}
	p.setOK()
	return nil
}

func (p *Pump) push(ctx context.Context, id string, deleted bool) error {
	if deleted {
		err := p.client.Delete(ctx, id)
		if err != nil && client.StatusCode(err) != http.StatusNotFound {
			return err
		}
		p.mu.Lock()
		delete(p.remote, id)
		p.mu.Unlock()
		return nil
	}
	st, body, ok := p.local.Get(id)
	if !ok {
		return p.push(ctx, id, true)
	}
	remote, err := p.ensure(ctx, st)
	if err != nil {
		return err
	}
	if err := p.pushBody(ctx, st, body); err != nil {
		return err
	}
	return p.pushMeta(ctx, st, remote)
}

func (p *Pump) ensure(ctx context.Context, st store.Stream) (store.Stream, error) {
	remote, err := p.client.Get(ctx, st.ID)
	if err == nil {
		return *remote, nil
	}
	if client.StatusCode(err) != http.StatusNotFound {
		return store.Stream{}, err
	}
	meta := map[string]string{}
	for k, v := range st.Meta {
		meta[k] = v
	}
	if p.machine != "" {
		meta["machine"] = p.machine
	}
	_, err = p.client.Create(ctx, store.CreateRequest{
		ID:           st.ID,
		Title:        st.Title,
		Kind:         st.Kind,
		Status:       st.Status,
		ContentType:  st.ContentType,
		SessionID:    st.SessionID,
		SessionTitle: st.SessionTitle,
		Meta:         meta,
	})
	if err != nil && client.StatusCode(err) != http.StatusConflict {
		return store.Stream{}, err
	}
	remote, err = p.client.Get(ctx, st.ID)
	if err != nil {
		return store.Stream{}, err
	}
	return *remote, nil
}

func (p *Pump) pushBody(ctx context.Context, st store.Stream, body []byte) error {
	sum := sha256.Sum256(body)
	p.mu.Lock()
	known := p.remote[st.ID]
	p.mu.Unlock()
	if known.ok && known.sum == sum {
		return nil
	}
	send := func(delta []byte) error {
		if len(delta) == 0 {
			p.remember(st.ID, body)
			return nil
		}
		if _, err := p.client.Append(ctx, st.ID, delta); err != nil {
			return err
		}
		p.remember(st.ID, body)
		return nil
	}
	if known.ok && known.n <= len(body) && sha256.Sum256(body[:known.n]) == known.sum {
		return send(body[known.n:])
	}
	remoteBody, err := p.client.Content(ctx, st.ID)
	if err != nil {
		return err
	}
	rsum := sha256.Sum256(remoteBody)
	if rsum == sum {
		p.remember(st.ID, body)
		return nil
	}
	if len(remoteBody) <= len(body) && sha256.Sum256(body[:len(remoteBody)]) == rsum {
		return send(body[len(remoteBody):])
	}
	if _, err := p.client.SetContent(ctx, st.ID, body, bodyType(st)); err != nil {
		return err
	}
	p.remember(st.ID, body)
	return nil
}

func (p *Pump) pushMeta(ctx context.Context, st, remote store.Stream) error {
	patch := store.PatchRequest{}
	changed := false
	if st.Title != "" && st.Title != remote.Title {
		title := st.Title
		patch.Title = &title
		changed = true
	}
	if st.Status != "" && st.Status != remote.Status && st.ExitCode == nil {
		status := st.Status
		patch.Status = &status
		changed = true
	}
	if st.ExitCode != nil && (remote.ExitCode == nil || *remote.ExitCode != *st.ExitCode) {
		code := *st.ExitCode
		patch.ExitCode = &code
		changed = true
	}
	meta := map[string]string{}
	if p.machine != "" && (remote.Meta == nil || remote.Meta["machine"] != p.machine) {
		meta["machine"] = p.machine
	}
	if len(meta) > 0 {
		patch.Meta = meta
		changed = true
	}
	if changed {
		if _, err := p.client.Patch(ctx, st.ID, patch); err != nil {
			return err
		}
	}
	if st.SessionID != "" && st.SessionTitle != "" && st.SessionTitle != remote.SessionTitle {
		if _, err := p.client.SetSessionTitle(ctx, st.SessionID, st.SessionTitle); err != nil {
			return err
		}
	}
	return nil
}

func (p *Pump) remember(id string, body []byte) {
	p.mu.Lock()
	p.remote[id] = remoteState{n: len(body), sum: sha256.Sum256(body), ok: true}
	p.mu.Unlock()
}

func (p *Pump) setOK() {
	p.mu.Lock()
	p.ok = true
	p.err = ""
	p.mu.Unlock()
}

func (p *Pump) setErr(err error) {
	p.mu.Lock()
	p.ok = false
	if err != nil {
		p.err = err.Error()
	}
	p.mu.Unlock()
}

func (p *Pump) Status(link cloudlink.Link) cloudlink.Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloudlink.Status{
		Linked:    true,
		URL:       link.URL,
		Machine:   link.Machine,
		Connected: p.ok,
		Error:     p.err,
	}
}

func bodyType(st store.Stream) string {
	if st.ContentType != "" {
		return st.ContentType
	}
	switch st.Kind {
	case store.KindHTML:
		return "text/html; charset=utf-8"
	case store.KindJSON:
		return "application/json"
	case store.KindImage:
		return "application/octet-stream"
	default:
		return "text/plain; charset=utf-8"
	}
}
