package gcs

import (
	"context"
	"sync"
)

// Mem is an in-memory bucket for tests. Generation 0 means the object is absent.
type Mem struct {
	mu   sync.Mutex
	objs map[string]*memObj
}

type memObj struct {
	gen  int64
	body []byte
}

func NewMem() *Mem {
	return &Mem{objs: map[string]*memObj{}}
}

func (m *Mem) Get(_ context.Context, name string) (Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.objs[name]
	if !ok {
		return Object{}, ErrNotFound
	}
	return Object{Name: name, Generation: o.gen, Body: append([]byte(nil), o.body...)}, nil
}

func (m *Mem) Put(_ context.Context, name string, body []byte, ifGenerationMatch *int64) (Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var gen int64
	if o, ok := m.objs[name]; ok {
		gen = o.gen
	}
	if ifGenerationMatch != nil && *ifGenerationMatch != gen {
		return Object{}, ErrPrecondition
	}
	gen++
	m.objs[name] = &memObj{gen: gen, body: append([]byte(nil), body...)}
	return Object{Name: name, Generation: gen, Body: append([]byte(nil), body...)}, nil
}

func (m *Mem) List(_ context.Context, prefix string) ([]Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Object
	for name, o := range m.objs {
		if len(name) >= len(prefix) && name[:len(prefix)] == prefix {
			out = append(out, Object{Name: name, Generation: o.gen})
		}
	}
	return out, nil
}

func (m *Mem) Delete(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objs[name]; !ok {
		return ErrNotFound
	}
	delete(m.objs, name)
	return nil
}
