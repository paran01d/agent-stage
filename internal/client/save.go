package client

import (
	"context"
	"net/http"

	"github.com/paran01d/agent-stage/internal/archive"
)

type FilesStatus struct {
	Linked   bool   `json:"linked"`
	Email    string `json:"email,omitempty"`
	FolderID string `json:"folder_id,omitempty"`
}

func (c *Client) Files(ctx context.Context) (*FilesStatus, error) {
	var st FilesStatus
	if err := c.do(ctx, http.MethodGet, "/api/v1/files", nil, "", &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Client) SaveStream(ctx context.Context, id string) (*archive.Record, error) {
	var rec archive.Record
	if err := c.do(ctx, http.MethodPost, "/api/v1/streams/"+id+"/save", map[string]any{}, "application/json", &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (c *Client) Archive(ctx context.Context) ([]archive.Record, error) {
	var wrap struct {
		Items []archive.Record `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/archive", nil, "", &wrap); err != nil {
		return nil, err
	}
	return wrap.Items, nil
}
