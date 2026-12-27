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

const (
	dialTimeout = 5 * time.Second
	nameTimeout = discover.Longest // with dialTimeout it is not more than defaultTimeout
)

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
	system func(ctx context.Context, host string) ([]netip.Addr, error)
	mdns   func(ctx context.Context, host string) (netip.Addr, time.Duration, error)

	mu    sync.Mutex
	known map[string]knownAddress // from mdns: each request with the token is a new connection
}

type knownAddress struct {
	address netip.Addr
	until   time.Time
}

var localNames = &resolver{system: askSystem, mdns: discover.Lookup}

func askSystem(ctx context.Context, host string) ([]netip.Addr, error) {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		addresses, err = net.DefaultResolver.LookupNetIP(ctx, "ip6", host)
	}
	return addresses, err
}

func (r *resolver) dial(ctx context.Context, host, port string) (net.Conn, error) {
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	if address, ok := r.recall(name); ok {
		conn, err := dialAny(ctx, []netip.Addr{address}, port)
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		r.forget(name) // the device can have a new address
	}
	addresses, err := r.find(ctx, name)
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err}
	}
	return dialAny(ctx, addresses, port)
}

// dialAny connects to the first address that accepts it, within dialTimeout for all. It only connects: what
// is sent afterwards, and the check of the id before it, is on this one connection and never repeated at
// the next address.
func dialAny(ctx context.Context, addresses []netip.Addr, port string) (net.Conn, error) {
	deadline := time.Now().Add(dialTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var first error
	for i, address := range addresses {
		share := time.Until(deadline) / time.Duration(len(addresses)-i)
		if first != nil && (share <= 0 || ctx.Err() != nil) {
			break
		}
		dialer := net.Dialer{Deadline: time.Now().Add(share)}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// find returns the first answer. It fails when both ways have failed, or after nameTimeout.
func (r *resolver) find(ctx context.Context, name string) ([]netip.Addr, error) {
	limited, cancel := context.WithTimeout(ctx, nameTimeout)
	defer cancel()
	type answer struct {
		addresses []netip.Addr
		ttl       time.Duration
		err       error
	}
	fromSystem, fromNetwork := make(chan answer, 1), make(chan answer, 1)
	go func() {
		// With a dot at the end, or a search domain could make another name of it: desk.local.example.org.
		addresses, err := r.system(limited, name+".")
		if err == nil && len(addresses) == 0 {
			err = discover.ErrNotFound
		}
		fromSystem <- answer{addresses: addresses, err: err}
	}()

	select {
	case a := <-fromSystem:
		if a.err == nil {
			return a.addresses, nil
		}
		fromSystem = nil
	case <-time.After(headStart):
	}
	go func() {
		address, ttl, err := r.mdns(limited, name)
		fromNetwork <- answer{[]netip.Addr{address}, ttl, err}
	}()
	for {
		select {
		case a := <-fromSystem:
			if a.err == nil {
				return a.addresses, nil
			}
			fromSystem = nil
		case a := <-fromNetwork:
			if a.err == nil {
				r.remember(name, a.addresses[0], a.ttl) // only here: an answer that was not used must not be used next time
				return a.addresses, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Asking goes on until the time is up, so it is over for the system too, unless nothing could be asked.
			if fromSystem == nil || limited.Err() != nil {
				return nil, a.err
			}
			fromNetwork = nil
		case <-limited.Done():
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, discover.ErrNotFound
		}
		if fromSystem == nil && fromNetwork == nil {
			return nil, discover.ErrNotFound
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
