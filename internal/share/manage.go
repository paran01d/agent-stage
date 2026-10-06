package share

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// StartRequest overrides defaults for one share. Empty fields use the sharer defaults.
type StartRequest struct {
	Every  string `json:"every,omitempty"`
	Topic  string `json:"topic,omitempty"`
	Server string `json:"server,omitempty"`
	Viewer string `json:"viewer,omitempty"`
}

// Result is the link a person opens. The key is in the URL fragment.
type Result struct {
	URL  string `json:"url"`
	Live bool   `json:"live"`
}

// Sharer publishes a stream from the daemon. A second share of the same id
// returns the link already handed out.
type Sharer struct {
	StageURL   string
	Ntfy       string
	Every      time.Duration
	ViewerPage string
	ViewerHTML []byte
	Log        func(string, ...any)

	mu   sync.Mutex
	jobs map[string]*shareJob
}

type shareJob struct {
	mu        sync.Mutex
	url       string
	live      bool
	err       error
	cancel    context.CancelFunc
	ready     chan struct{}
	readyOnce sync.Once
}

func (s *Sharer) Share(ctx context.Context, id, every, topic, ntfyServer, viewer string) (string, bool, error) {
	if strings.TrimSpace(s.StageURL) == "" {
		return "", false, fmt.Errorf("share stage URL is not set")
	}
	req := StartRequest{Every: every, Topic: topic, Server: ntfyServer, Viewer: viewer}
	s.mu.Lock()
	if s.jobs == nil {
		s.jobs = map[string]*shareJob{}
	}
	if job, ok := s.jobs[id]; ok {
		s.mu.Unlock()
		res, err := waitJob(ctx, job)
		return res.URL, res.Live, err
	}
	runCtx, cancel := context.WithCancel(context.Background())
	job := &shareJob{cancel: cancel, ready: make(chan struct{})}
	s.jobs[id] = job
	s.mu.Unlock()
	go s.run(runCtx, job, id, req)
	res, err := waitJob(ctx, job)
	return res.URL, res.Live, err
}

// Current returns a link that is already published. It does not start a share.
func (s *Sharer) Current(id string) (string, bool, bool) {
	s.mu.Lock()
	job := s.jobs[id]
	s.mu.Unlock()
	if job == nil {
		return "", false, false
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.url == "" {
		return "", false, false
	}
	return job.url, job.live, true
}

// Stop cancels the publisher for id. The link is forgotten.
func (s *Sharer) Stop(id string) {
	s.mu.Lock()
	job := s.jobs[id]
	delete(s.jobs, id)
	s.mu.Unlock()
	if job != nil && job.cancel != nil {
		job.cancel()
	}
}

func waitJob(ctx context.Context, job *shareJob) (Result, error) {
	select {
	case <-job.ready:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	job.mu.Lock()
	defer job.mu.Unlock()
	if job.url == "" {
		if job.err != nil {
			return Result{}, job.err
		}
		return Result{}, fmt.Errorf("share did not start")
	}
	return Result{URL: job.url, Live: job.live}, nil
}

func (s *Sharer) run(ctx context.Context, job *shareJob, id string, req StartRequest) {
	defer s.finish(job, id, nil)
	every := s.Every
	if every <= 0 {
		every = DefaultEvery
	}
	if req.Every != "" {
		d, err := time.ParseDuration(req.Every)
		if err != nil {
			s.finish(job, id, fmt.Errorf("every: %w", err))
			return
		}
		if d > 0 {
			every = d
		}
	}
	server := strings.TrimRight(req.Server, "/")
	if server == "" {
		server = strings.TrimRight(s.Ntfy, "/")
	}
	if server == "" {
		server = DefaultServer
	}
	topic := strings.TrimSpace(req.Topic)
	if topic == "" {
		var err error
		topic, err = NewTopic()
		if err != nil {
			s.finish(job, id, err)
			return
		}
	}
	if err := ValidTopic(topic); err != nil {
		s.finish(job, id, err)
		return
	}
	key, err := NewKey()
	if err != nil {
		s.finish(job, id, err)
		return
	}
	page := strings.TrimSpace(req.Viewer)
	if page == "" {
		page = s.ViewerPage
	}
	if page == "" && len(s.ViewerHTML) > 0 {
		uploaded, err := EnsurePublicViewer(ctx, s.ViewerHTML)
		if err != nil {
			if s.Log != nil {
				s.Log("public viewer unavailable: %v", err)
			}
		} else {
			page = uploaded
		}
	}
	if page == "" {
		page = strings.TrimRight(s.StageURL, "/") + "/share"
	}
	pub := &Publisher{BaseURL: server, Topic: topic, Key: key}
	err = Follow(ctx, Options{
		StageURL:   s.StageURL,
		StreamID:   id,
		Every:      every,
		ViewerPage: page,
		Pub:        pub,
		OnReady: func(info Ready) {
			job.mu.Lock()
			job.url = info.URL
			job.live = info.Live
			job.mu.Unlock()
			s.finish(job, id, nil)
		},
		OnError: func(err error) {
			if s.Log != nil && err != nil {
				s.Log("share %s: %v", id, err)
			}
		},
	})
	if err != nil {
		s.finish(job, id, err)
	}
}

func (s *Sharer) finish(job *shareJob, id string, err error) {
	job.mu.Lock()
	if err != nil && job.url == "" {
		job.err = err
	}
	failed := job.url == "" && job.err != nil
	job.mu.Unlock()
	if failed {
		s.mu.Lock()
		if s.jobs[id] == job {
			delete(s.jobs, id)
		}
		s.mu.Unlock()
	}
	job.readyOnce.Do(func() { close(job.ready) })
}
