package pump

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/paran01d/agent-stage/internal/client"
)

// Remote mints share links on the cloud board after the stream has been pushed.
type Remote struct {
	Ctrl *Controller
	HTTP *http.Client
}

func NewRemote(ctrl *Controller) *Remote {
	return &Remote{Ctrl: ctrl, HTTP: &http.Client{}}
}

func (r *Remote) Share(ctx context.Context, id, _ string) (string, error) {
	if err := r.Ctrl.Sync(ctx, id); err != nil {
		return "", err
	}
	c, err := r.client()
	if err != nil {
		return "", err
	}
	info, err := c.Share(ctx, id, nil)
	if err != nil {
		return "", err
	}
	return info.URL, nil
}

func (r *Remote) Current(ctx context.Context, id, _ string) (string, bool) {
	c, err := r.client()
	if err != nil {
		return "", false
	}
	info, err := c.ShareCurrent(ctx, id)
	if err != nil || info.URL == "" {
		return "", false
	}
	return info.URL, true
}

func (r *Remote) Stop(ctx context.Context, id string) error {
	c, err := r.client()
	if err != nil {
		return nil
	}
	err = c.Unshare(ctx, id)
	if client.StatusCode(err) == http.StatusNotFound {
		return nil
	}
	return err
}

func (r *Remote) Resolve(string) (string, bool) { return "", false }

func (r *Remote) client() (*client.Client, error) {
	base, token, ok := r.Ctrl.endpoint()
	if !ok {
		return nil, errors.New("run stage cloud login")
	}
	c := client.New(strings.TrimRight(base, "/"))
	c.Token = token
	if r.HTTP != nil {
		c.HTTP = r.HTTP
	}
	return c, nil
}
