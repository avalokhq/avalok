package objstore

import (
	"sync"

	"github.com/avalokhq/avalok/internal/model"
)

// ClientCache reuses one SDK client per saved connection. Entries are keyed by connection ID
// and invalidated when the connection's UpdatedAt changes (config or secret edited). Unsaved
// connections (empty ID) are never cached. Replaced clients are not closed because running
// tails may still hold them; SDK clients here are cheap HTTP wrappers.
type ClientCache[T any] struct {
	mu sync.Mutex
	m  map[string]cacheEntry[T]
}

type cacheEntry[T any] struct {
	version int64
	client  T
}

// Get returns the cached client for conn, building it with build when missing or stale.
func (c *ClientCache[T]) Get(conn *model.Connection, build func() (T, error)) (T, error) {
	if conn.ID == "" {
		return build()
	}
	version := conn.UpdatedAt.UnixNano()
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[conn.ID]; ok && e.version == version {
		return e.client, nil
	}
	client, err := build()
	if err != nil {
		var zero T
		return zero, err
	}
	if c.m == nil {
		c.m = map[string]cacheEntry[T]{}
	}
	c.m[conn.ID] = cacheEntry[T]{version: version, client: client}
	return client, nil
}
