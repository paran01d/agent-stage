package cloudlink

import "context"

// Link is one laptop's connection to the shared board.
type Link struct {
	URL     string `json:"url"`
	Token   string `json:"token"`
	Machine string `json:"machine"`
}

// Status is what `stage cloud status` prints.
type Status struct {
	Linked    bool   `json:"linked"`
	URL       string `json:"url,omitempty"`
	Machine   string `json:"machine,omitempty"`
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
}

// Control is the local daemon's pump. The cloud process does not set one.
type Control interface {
	Configure(context.Context, Link)
	Stop()
	Status() Status
	Sync(context.Context, string) error
}
