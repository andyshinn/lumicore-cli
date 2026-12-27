package api

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/discover"
)

var (
	home   = netip.MustParseAddr("127.0.0.1")
	noName = func(context.Context, string) ([]netip.Addr, error) {
		return nil, &net.DNSError{IsNotFound: true}
	}
	noReply = func(ctx context.Context, _ string) ([]netip.Addr, error) { <-ctx.Done(); return nil, ctx.Err() }
)

func listen(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func dialOnce(t *testing.T, r *resolver, port string) error {
	t.Helper()
	conn, err := r.dial(t.Context(), "Lumicore.local.", port)
	if err == nil {
		_ = conn.Close()
	}
	return err
}

func TestSystemKnowsTheName(t *testing.T) {
	r := &resolver{
		system: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host != "lumicore.local." {
				t.Errorf("asked the system for %q, which a search domain could change", host)
			}
			return []netip.Addr{home}, nil
		},
		mdns: func(context.Context, string) (netip.Addr, time.Duration, error) {
			t.Error("asked the network")
			return netip.Addr{}, 0, discover.ErrNotFound
		},
	}
	if err := dialOnce(t, r, listen(t)); err != nil {
		t.Error(err)
	}
}

func TestSystemDoesNotKnowTheName(t *testing.T) {
	for name, system := range map[string]func(context.Context, string) ([]netip.Addr, error){"no": noName, "silent": noReply} {
		var asked atomic.Int32
		address := home
		r := &resolver{system: system, mdns: func(_ context.Context, host string) (netip.Addr, time.Duration, error) {
			if host != "lumicore.local" {
				t.Errorf("asked for %s", host)
			}
			asked.Add(1)
			return address, time.Minute, nil
		}}
		port := listen(t)
		for range 3 {
			if err := dialOnce(t, r, port); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if n := asked.Load(); n != 1 {
			t.Errorf("%s: asked %d times", name, n)
		}

		r.remember("lumicore.local", home, -time.Second) // too old
		if err := dialOnce(t, r, port); err != nil || asked.Load() != 2 {
			t.Errorf("%s: %v, asked %d times", name, err, asked.Load())
		}
	}
}

// The device got a new address after it was asked for the last one.
func TestAddressIsOutOfDate(t *testing.T) {
	r := &resolver{system: noName, mdns: func(context.Context, string) (netip.Addr, time.Duration, error) {
		return home, time.Minute, nil
	}}
	port := listen(t)
	r.remember("lumicore.local", netip.MustParseAddr("::1"), time.Minute) // nothing listens there
	if err := dialOnce(t, r, port); err != nil {
		t.Error(err)
	}
}

func TestNameIsNotFound(t *testing.T) {
	r := &resolver{system: noName, mdns: func(context.Context, string) (netip.Addr, time.Duration, error) {
		return netip.Addr{}, 0, discover.ErrNotFound
	}}
	err := dialOnce(t, r, "80")
	if !errors.Is(err, discover.ErrNotFound) || !isDialError(err) {
		t.Errorf("got %v", err)
	}

	// The network cannot be asked, and the system is only slow.
	r.mdns = func(context.Context, string) (netip.Addr, time.Duration, error) {
		return netip.Addr{}, 0, discover.ErrNoNetwork
	}
	r.system = func(context.Context, string) ([]netip.Addr, error) {
		time.Sleep(headStart + 100*time.Millisecond)
		return []netip.Addr{home}, nil
	}
	if err := dialOnce(t, r, listen(t)); err != nil {
		t.Error(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.system = noReply
	if _, err := r.dial(ctx, "lumicore.local", "80"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

// Both know an address, and the system is a little faster. The other answer must not be used the next time.
func TestUnusedAnswerIsForgotten(t *testing.T) {
	answered := make(chan struct{})
	r := &resolver{
		system: func(context.Context, string) ([]netip.Addr, error) {
			time.Sleep(headStart + 50*time.Millisecond)
			return []netip.Addr{home}, nil
		},
		mdns: func(ctx context.Context, _ string) (netip.Addr, time.Duration, error) {
			defer close(answered)
			<-ctx.Done() // find has returned
			return netip.IPv6Loopback(), time.Minute, nil
		},
	}
	if err := dialOnce(t, r, listen(t)); err != nil {
		t.Fatal(err)
	}
	<-answered
	time.Sleep(20 * time.Millisecond)
	if address, ok := r.recall("lumicore.local"); ok {
		t.Errorf("remembers %v", address)
	}
}

func TestNextAddressIsTried(t *testing.T) {
	r := &resolver{system: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.IPv6Loopback(), home}, nil // nothing listens at the first
	}}
	if err := dialOnce(t, r, listen(t)); err != nil {
		t.Error(err)
	}
}
