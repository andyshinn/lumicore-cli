package api

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

// NoWait makes retries follow at once.
func NoWait(c *Client) {
	c.wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
}

// UsesProxy tells whether the client would look for a proxy.
func UsesProxy(c *Client) bool { return c.plain.Proxy != nil || oneConnection().Proxy != nil }

// LocalName lets the system know each .local name, until the end of the test. This computer is only the
// second address, and nothing listens at the first.
func LocalName(t *testing.T) {
	before := localNames
	t.Cleanup(func() { localNames = before })
	localNames = &resolver{system: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.IPv6Loopback(), home}, nil
	}}
}

// LocalNameFromNetwork is the same with an answer from mDNS.
func LocalNameFromNetwork(t *testing.T) {
	before := localNames
	t.Cleanup(func() { localNames = before })
	localNames = &resolver{system: noName, mdns: func(context.Context, string) (netip.Addr, time.Duration, error) {
		return home, time.Minute, nil
	}}
}
