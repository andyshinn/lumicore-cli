package api

import (
	"context"
	"time"
)

// NoWait makes retries follow at once.
func NoWait(c *Client) {
	c.wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
}

// UsesProxy tells whether the client would look for a proxy.
func UsesProxy(c *Client) bool { return c.plain.Proxy != nil || oneConnection().Proxy != nil }
