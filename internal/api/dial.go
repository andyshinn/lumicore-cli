package api

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/discover"
)

const dialTimeout = 5 * time.Second

// dial tries IPv4 first and alone: the device has no IPv6 address, and asking for one can take
// seconds with .local names.
func dial(ctx context.Context, _, address string) (net.Conn, error) {
	if host, port, err := net.SplitHostPort(address); err == nil && discover.IsLocal(host) {
		return localNames.dial(ctx, host, port)
	}
	dialer := net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp4", address)
	var noAddress *net.AddrError
	var noName *net.DNSError
	if errors.As(err, &noAddress) || (errors.As(err, &noName) && noName.IsNotFound) {
		if conn6, err6 := dialer.DialContext(ctx, "tcp6", address); err6 == nil {
			return conn6, nil
		} else if noAddress != nil {
			return nil, err6
		}
	}
	return conn, err
}

// headStart is what the system gets before the CLI asks the network itself.
const headStart = 500 * time.Millisecond

// resolver finds .local names. The system goes first: it can have the answer already, and also knows
// /etc/hosts. The static binary cannot ask Avahi on Linux though, so then the CLI uses mDNS itself.
//
// This does not tell who is at the address. The client asks for the id on each connection that gets the token.
type resolver struct {
	system func(ctx context.Context, host string) (netip.Addr, error)
	mdns   func(ctx context.Context, host string) (netip.Addr, time.Duration, error)

	mu    sync.Mutex
	known map[string]knownAddress // from mdns: each request with the token is a new connection
}

type knownAddress struct {
	address netip.Addr
	until   time.Time
}

var localNames = &resolver{system: askSystem, mdns: discover.Lookup}

func askSystem(ctx context.Context, host string) (netip.Addr, error) {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		addresses, err = net.DefaultResolver.LookupNetIP(ctx, "ip6", host)
	}
	if err != nil {
		return netip.Addr{}, err
	}
	return addresses[0].Unmap(), nil // there is one if there is no error
}

func (r *resolver) dial(ctx context.Context, host, port string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: dialTimeout}
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	if address, ok := r.recall(name); ok {
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address.String(), port))
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		r.forget(name) // the device can have a new address
	}
	address, err := r.find(ctx, name)
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err}
	}
	return dialer.DialContext(ctx, "tcp", net.JoinHostPort(address.String(), port))
}

// find returns the first answer. It fails when both ways have failed, or after dialTimeout.
func (r *resolver) find(ctx context.Context, name string) (netip.Addr, error) {
	limited, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	type answer struct {
		address netip.Addr
		err     error
	}
	fromSystem, fromNetwork := make(chan answer, 1), make(chan answer, 1)
	go func() {
		address, err := r.system(limited, name)
		fromSystem <- answer{address, err}
	}()
	askNetwork := func() {
		address, ttl, err := r.mdns(limited, name)
		if err == nil {
			r.remember(name, address, ttl)
		}
		fromNetwork <- answer{address, err}
	}

	select {
	case a := <-fromSystem:
		if a.err == nil {
			return a.address, nil
		}
		fromSystem = nil
	case <-time.After(headStart):
	}
	go askNetwork()
	for {
		select {
		case a := <-fromSystem:
			if a.err == nil {
				return a.address, nil
			}
			fromSystem = nil
		case a := <-fromNetwork:
			if a.err == nil {
				return a.address, nil
			}
			if ctx.Err() != nil {
				return netip.Addr{}, ctx.Err()
			}
			// Asking goes on until the time is up, so it is over for the system too, unless nothing could be asked.
			if fromSystem == nil || limited.Err() != nil {
				return netip.Addr{}, a.err
			}
			fromNetwork = nil
		case <-limited.Done():
			if ctx.Err() != nil {
				return netip.Addr{}, ctx.Err()
			}
			return netip.Addr{}, discover.ErrNotFound
		}
	}
}

func (r *resolver) recall(name string) (netip.Addr, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.known[name]
	return k.address, ok && time.Now().Before(k.until)
}

func (r *resolver) remember(name string, address netip.Addr, ttl time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.known == nil {
		r.known = map[string]knownAddress{}
	}
	r.known[name] = knownAddress{address, time.Now().Add(ttl)}
}

func (r *resolver) forget(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.known, name)
}
