// Package discover finds devices with mDNS (§6.1 of the firmware's design) and resolves .local names.
//
// It only asks, and only over IPv4: the firmware has no IPv6 address. Everything that comes back is from
// anybody on the network, so nothing here is proof of what a device is.
package discover

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/miekg/dns"
)

const (
	// Window is long enough for a device whose Wi-Fi loses one or two of the questions.
	Window = 3 * time.Second

	// Longest is how long to ask while nobody answers. After a burst of mDNS packets an access point can pass
	// questions on 5 s late, to all devices.
	Longest = 10 * time.Second

	// MaxTTL is the longest time for which the address of a name may be kept.
	MaxTTL = 2 * time.Minute

	service      = "_lumicore._tcp.local."
	maxInstances = 256 // a network cannot fill the memory
)

// ErrNotFound means that nobody answered to a name.
var ErrNotFound = errors.New("no device in this network answers to this name")

// Device is what a device says about itself. The texts are not trusted.
type Device struct {
	ID      string     `json:"id"` // 12 hex digits. The only thing that identifies a device
	Name    string     `json:"name"`
	Host    string     `json:"host"` // ends in .local. Can move to another device
	Address netip.Addr `json:"address"`
	Port    uint16     `json:"port"`
	Version string     `json:"version"`
	API     string     `json:"api"`
}

// Log gets a line about what happens. It can be nil.
type Log func(format string, args ...any)

// Browse looks for devices for the time of Window, and while there is none, up to Longest. Finding none is not
// an error, but not being able to ask is. If wait is not 0, it looks for exactly that time instead.
func Browse(ctx context.Context, wait time.Duration, log Log) ([]Device, error) {
	n, err := open(log)
	if err != nil {
		return nil, err
	}
	if wait != 0 {
		return n.browse(ctx, wait, wait)
	}
	return n.browse(ctx, Window, Longest)
}

func (n *network) browse(ctx context.Context, window, longest time.Duration) ([]Device, error) {
	limited, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	found := collector{instances: map[key]*instance{}, addresses: map[key][]netip.Addr{}}
	start := time.Now()
	rounds := 0 // since there is a device
	questions := func() []dns.Question {
		if len(found.devices(func(string, ...any) {})) > 0 {
			rounds++
		} else {
			rounds = 0 // the only one has said goodbye
		}
		// After the first device there is one more round for others: what delays one delays all.
		if rounds > 1 && time.Since(start) >= window {
			return nil
		}
		return found.questions()
	}
	err := n.ask(limited, questions, func(from netip.Addr, m *dns.Msg) bool {
		found.add(from, m)
		return false
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	return found.devices(n.log), nil
}

// Lookup asks for the IPv4 address of a name for which IsLocal is true, until ctx ends. The answer
// can be kept for as long as the duration says.
func Lookup(ctx context.Context, name string) (netip.Addr, time.Duration, error) {
	n, err := open(nil)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	return n.lookup(ctx, name)
}

func (n *network) lookup(ctx context.Context, name string) (netip.Addr, time.Duration, error) {
	name = dns.Fqdn(name)
	var address netip.Addr
	var ttl time.Duration
	question := []dns.Question{{Name: name, Qtype: dns.TypeA, Qclass: dns.ClassINET}}
	err := n.ask(ctx, func() []dns.Question { return question }, func(_ netip.Addr, m *dns.Msg) bool {
		for _, r := range records(m) {
			a, ok := r.(*dns.A)
			if !ok || a.Hdr.Ttl == 0 || !strings.EqualFold(a.Hdr.Name, name) {
				continue
			}
			if ip, ok := usable(a); ok {
				address, ttl = ip, min(time.Duration(a.Hdr.Ttl)*time.Second, MaxTTL)
				return true
			}
		}
		return false
	})
	if errors.Is(err, context.DeadlineExceeded) {
		err = ErrNotFound
	}
	return address, ttl, err
}

// IsLocal tells whether a name is one that mDNS has: one label and .local.
func IsLocal(host string) bool {
	label, rest, _ := strings.Cut(strings.TrimSuffix(host, "."), ".")
	return label != "" && len(label) <= 63 && strings.EqualFold(rest, "local")
}

// key keeps what one sender says apart from all others: two devices can have the same name for a while,
// until one of them has changed it.
type key struct {
	from netip.Addr
	name string // lower case
}

type instance struct {
	name, host string
	port       uint16
	text       map[string]string // nil: not known yet
}

type collector struct {
	instances map[key]*instance
	addresses map[key][]netip.Addr
}

func (c *collector) add(from netip.Addr, m *dns.Msg) {
	fresh := map[key]bool{} // addresses of one message belong together
	for _, r := range records(m) {
		name := r.Header().Name
		at := key{from, strings.ToLower(name)}
		gone := r.Header().Ttl == 0
		switch r := r.(type) {
		case *dns.PTR:
			if !strings.EqualFold(name, service) {
				continue
			}
			if gone {
				delete(c.instances, key{from, strings.ToLower(r.Ptr)})
				continue
			}
			c.instance(from, r.Ptr)
		case *dns.SRV:
			if i := c.instance(from, name); i != nil && !gone {
				i.host, i.port = r.Target, r.Port
			}
		case *dns.TXT:
			if i := c.instance(from, name); i != nil && !gone {
				i.text = parseText(r.Txt)
			}
		case *dns.A:
			address, ok := usable(r)
			if !ok || gone || (c.addresses[at] == nil && len(c.addresses) >= maxInstances) {
				continue
			}
			if !fresh[at] {
				fresh[at], c.addresses[at] = true, nil
			}
			c.addresses[at] = append(c.addresses[at], address)
		}
	}
}

// instance returns what is known about a device's service, or nil if the name is not one.
func (c *collector) instance(from netip.Addr, name string) *instance {
	labels := dns.SplitDomainName(name)
	if len(labels) != 4 || !strings.EqualFold(strings.Join(labels[1:], ".")+".", service) {
		return nil
	}
	at := key{from, strings.ToLower(name)}
	i := c.instances[at]
	if i == nil && len(c.instances) < maxInstances {
		i = &instance{name: name}
		c.instances[at] = i
	}
	return i
}

// questions asks for all devices, and for what is still missing of those that did not tell everything at once.
func (c *collector) questions() []dns.Question {
	all := []dns.Question{{Name: service, Qtype: dns.TypePTR, Qclass: dns.ClassINET}}
	for at, i := range c.instances {
		if len(all) > 20 {
			break // it must fit into one packet
		}
		switch {
		case i.host == "":
			all = append(all, dns.Question{Name: i.name, Qtype: dns.TypeSRV, Qclass: dns.ClassINET})
		case c.addresses[key{at.from, strings.ToLower(i.host)}] == nil:
			all = append(all, dns.Question{Name: i.host, Qtype: dns.TypeA, Qclass: dns.ClassINET})
		}
		if i.text == nil {
			all = append(all, dns.Question{Name: i.name, Qtype: dns.TypeTXT, Qclass: dns.ClassINET})
		}
	}
	return all
}

// devices returns those with an id and an address. One that was heard of twice is there once, but the same
// id at two addresses is two entries: they contradict each other, and the user has to know.
func (c *collector) devices(log Log) []Device {
	list := []Device{}
	for at, i := range c.instances {
		addresses := c.addresses[key{at.from, strings.ToLower(i.host)}]
		if !validID(i.text["id"]) || i.port == 0 || len(addresses) == 0 {
			log("ignored %q from %s: no id, port or address", i.name, at.from)
			continue
		}
		address := addresses[0]
		if slices.Contains(addresses, at.from) {
			address = at.from // this one is known to work
		}
		list = append(list, Device{
			ID: i.text["id"], Name: unescape(dns.SplitDomainName(i.name)[0]), Host: unescape(strings.TrimSuffix(i.host, ".")),
			Address: address, Port: i.port, Version: i.text["version"], API: i.text["api"],
		})
	}
	slices.SortFunc(list, func(a, b Device) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID), a.Address.Compare(b.Address), cmp.Compare(a.Port, b.Port),
			cmp.Compare(a.Host, b.Host), cmp.Compare(a.Version, b.Version), cmp.Compare(a.API, b.API))
	})
	type place struct {
		id      string
		address netip.AddrPort
	}
	seen := map[place]bool{}
	return slices.DeleteFunc(list, func(d Device) bool {
		at := place{d.ID, netip.AddrPortFrom(d.Address, d.Port)}
		again := seen[at] // also under another name
		seen[at] = true
		return again
	})
}

// validID checks the format of FW §6.1.
func validID(id string) bool {
	return len(id) == 12 && strings.Trim(id, "0123456789abcdef") == ""
}

// parseText reads "key=value" strings. Keys have no case, and the first of several counts (RFC 6763 §6.4).
func parseText(entries []string) map[string]string {
	text := map[string]string{}
	for _, entry := range entries {
		name, value, _ := strings.Cut(unescape(entry), "=")
		name = strings.ToLower(name)
		if _, found := text[name]; !found {
			text[name] = value
		}
	}
	return text
}

// unescape undoes what the dns package does with names and texts: \. for a dot, \ddd for other bytes.
func unescape(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 == len(text) {
			out.WriteByte(text[i])
			continue
		}
		digit := func(at int) int { return int(text[at]) - '0' }
		if i+3 < len(text) && strings.Trim(text[i+1:i+4], "0123456789") == "" {
			out.WriteByte(byte(digit(i+1)*100 + digit(i+2)*10 + digit(i+3)))
			i += 3
			continue
		}
		i++
		out.WriteByte(text[i])
	}
	return out.String()
}

// records are those of an answer. The top bit of the class has another meaning in mDNS (RFC 6762 §10.2).
func records(m *dns.Msg) []dns.RR {
	return slices.DeleteFunc(slices.Concat(m.Answer, m.Extra), func(r dns.RR) bool {
		return r.Header().Class&^(1<<15) != dns.ClassINET
	})
}

func usable(a *dns.A) (netip.Addr, bool) {
	address, ok := netip.AddrFromSlice(a.A)
	address = address.Unmap()
	return address, ok && address.Is4() && (address.IsGlobalUnicast() || address.IsLinkLocalUnicast())
}
