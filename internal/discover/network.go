package discover

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

// ErrNoNetwork means that this computer is in no network where devices can be looked for.
var ErrNoNetwork = errors.New("this computer is not connected to a local network")

// SendError means that not one question could be sent.
type SendError struct{ Err error }

func (e *SendError) Error() string { return "cannot look for devices: " + e.Err.Error() }

func (e *SendError) Unwrap() error { return e.Err }

// The questions are sent again, because Wi-Fi loses multicast packets easily.
const pause = time.Second

// network is the sockets for questions, and where they go. It can be used once.
type network struct {
	group *net.UDPAddr
	local []netip.Prefix // of this computer
	conns []*net.UDPConn
	log   Log
}

// open makes two sockets for each interface, because each gets answers that the other one does not:
//   - One has a port of its own. Devices answer directly to it (RFC 6762 §6.7). It works if another
//     program does not share port 5353, and is what the firewall of Windows lets through.
//   - One shares port 5353. Devices answer to all. Firewalls of Linux often let only that through.
func open(log Log) (*network, error) {
	if log == nil {
		log = func(string, ...any) {}
	}
	n := &network{group: &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}, log: log}
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("cannot list the network interfaces: %w", err)
	}
	for _, i := range interfaces {
		// A VPN has no devices in it, and does not pass multicast on.
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		prefixes := prefixes(i)
		if len(prefixes) == 0 {
			continue
		}
		n.local = append(n.local, prefixes...)
		own, err := net.ListenUDP("udp4", nil)
		n.use(i, own, err)
		shared, err := net.ListenMulticastUDP("udp4", &i, n.group)
		n.use(i, shared, err)
	}
	if len(n.conns) == 0 {
		return nil, ErrNoNetwork
	}
	return n, nil
}

func (n *network) use(i net.Interface, conn *net.UDPConn, err error) {
	if err == nil {
		p := ipv4.NewPacketConn(conn)
		if err = errors.Join(p.SetMulticastInterface(&i), p.SetMulticastTTL(255)); err != nil {
			_ = conn.Close()
		}
	}
	if err != nil {
		n.log("%s: %v", i.Name, err)
		return
	}
	n.log("%s: asking from %s", i.Name, conn.LocalAddr())
	n.conns = append(n.conns, conn)
}

func prefixes(i net.Interface) []netip.Prefix {
	var all []netip.Prefix
	addresses, _ := i.Addrs() // without one it is of no use
	for _, a := range addresses {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
			all = append(all, p.Masked())
		}
	}
	return all
}

type packet struct {
	from netip.AddrPort
	m    *dns.Msg
}

// ask sends the questions, again and again, and gives each answer to take. It ends when take returns true or
// there are no more questions, or with the error of ctx. It closes the network.
func (n *network) ask(ctx context.Context, questions func() []dns.Question, take func(netip.Addr, *dns.Msg) bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // for the readers
	defer n.close()
	packets := make(chan packet)
	for _, conn := range n.conns {
		go read(ctx, conn, packets)
	}

	sent := false
	next := time.NewTimer(0)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-next.C:
			q := questions()
			if len(q) == 0 {
				return nil
			}
			if err := n.send(q); err == nil {
				sent = true
			} else if !sent {
				return err
			}
			next.Reset(pause)
		case p := <-packets:
			if !n.fromDevice(p) {
				continue
			}
			n.log("answer from %s with %d records", p.from, len(p.m.Answer)+len(p.m.Extra))
			if take(p.from.Addr(), p.m) {
				return nil
			}
		}
	}
}

// fromDevice drops questions of others, and what was sent from outside of the local network (RFC 6762 §11).
func (n *network) fromDevice(p packet) bool {
	return p.m.Response && p.m.Opcode == dns.OpcodeQuery && p.m.Rcode == dns.RcodeSuccess &&
		int(p.from.Port()) == n.group.Port &&
		slices.ContainsFunc(n.local, func(local netip.Prefix) bool { return local.Contains(p.from.Addr()) })
}

// send fails only if no socket could send.
func (n *network) send(questions []dns.Question) error {
	data, err := (&dns.Msg{Question: questions, Compress: true}).Pack()
	if err != nil {
		return fmt.Errorf("cannot make the question: %w", err)
	}
	var first error
	failed := 0
	for _, conn := range n.conns {
		if _, err := conn.WriteToUDP(data, n.group); err != nil {
			n.log("cannot send from %s: %v", conn.LocalAddr(), err)
			failed++
			if first == nil {
				first = err
			}
		}
	}
	if failed == len(n.conns) {
		return &SendError{first}
	}
	return nil
}

func (n *network) close() {
	for _, conn := range n.conns {
		_ = conn.Close()
	}
}

func read(ctx context.Context, conn *net.UDPConn, packets chan<- packet) {
	buffer := make([]byte, 9000) // the longest that mDNS allows
	for {
		size, from, err := conn.ReadFromUDPAddrPort(buffer)
		if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
			return
		}
		if err != nil {
			// Windows reports here that an earlier packet did not arrive, or that this one is too long.
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}
		m := new(dns.Msg)
		if m.Unpack(buffer[:size]) != nil {
			continue
		}
		select {
		case packets <- packet{netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), m}:
		case <-ctx.Done():
			return
		}
	}
}
