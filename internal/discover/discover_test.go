package discover

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/miekg/dns"
)

const (
	idA = "0102a3040abc"
	idB = "0102a3040def"
)

func quiet(string, ...any) {}

// announce is the answer of a device, with everything in one packet as the firmware sends it. label and the
// texts are escaped like in the dns package.
func announce(t testing.TB, label, host, address string, text ...string) *dns.Msg {
	t.Helper()
	name := label + "." + service
	return answer(t,
		service+" 4500 IN PTR "+name,
		name+" 120 IN SRV 0 0 80 "+host,
		txt(name, text...),
		host+" 120 IN A "+address)
}

func txt(name string, text ...string) string {
	line := name + " 4500 IN TXT"
	for _, s := range text {
		line += ` "` + s + `"`
	}
	return line
}

// answer packs the records and unpacks them, so that they are like those from the network.
func answer(t testing.TB, lines ...string) *dns.Msg {
	t.Helper()
	m := &dns.Msg{MsgHdr: dns.MsgHdr{Response: true, Authoritative: true}}
	for _, line := range lines {
		r, err := dns.NewRR(line)
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if r.Header().Rrtype != dns.TypePTR {
			r.Header().Class |= 1 << 15 // as mDNS does for records of one device
		}
		m.Answer = append(m.Answer, r)
	}
	data, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	got := new(dns.Msg)
	if err := got.Unpack(data); err != nil {
		t.Fatal(err)
	}
	return got
}

func newCollector() *collector {
	return &collector{instances: map[key]*instance{}, addresses: map[key][]netip.Addr{}}
}

func ip(text string) netip.Addr { return netip.MustParseAddr(text) }

func TestDeviceInOnePacket(t *testing.T) {
	c := newCollector()
	m := announce(t, `Desk\ v1\.2\ \195\188`, "desk.local.", "192.0.2.10", "ID="+idA, "id="+idB, "version=0.1.0", "api=/api/v1", "new=1", "flag")
	c.add(ip("192.0.2.10"), m)
	c.add(ip("192.0.2.10"), m)
	want := []Device{{idA, "Desk v1.2 ü", "desk.local", ip("192.0.2.10"), 80, "0.1.0", "/api/v1"}}
	if got := c.devices(quiet); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if q := c.questions(); len(q) != 1 {
		t.Errorf("still asks for %v", q)
	}
}

// Until one of them has changed it, two devices use the same name for themselves and their host.
func TestSameName(t *testing.T) {
	c := newCollector()
	c.add(ip("192.0.2.10"), announce(t, "Lumicore", "lumicore.local.", "192.0.2.10", "id="+idA))
	c.add(ip("192.0.2.11"), announce(t, "Lumicore", "lumicore.local.", "192.0.2.11", "id="+idB))
	got := c.devices(quiet)
	if len(got) != 2 || got[0].ID != idA || got[0].Address != ip("192.0.2.10") || got[1].ID != idB || got[1].Address != ip("192.0.2.11") {
		t.Errorf("got %+v", got)
	}
}

func TestSameID(t *testing.T) {
	c := newCollector()
	c.add(ip("192.0.2.10"), announce(t, "Lumicore", "lumicore.local.", "192.0.2.10", "id="+idA))
	c.add(ip("192.0.2.1"), announce(t, "Lumicore", "lumicore.local.", "192.0.2.10", "id="+idA)) // from a repeater
	if got := c.devices(quiet); len(got) != 1 {
		t.Errorf("one device: got %+v", got)
	}
	c.add(ip("192.0.2.66"), announce(t, "Lumicore", "lumicore.local.", "192.0.2.66", "id="+idA))
	if got := c.devices(quiet); len(got) != 2 {
		t.Errorf("two that contradict each other: got %+v", got)
	}
}

// A repeater still has the old name of a device, and another device is between the two in the list.
func TestSameDeviceWithTwoNames(t *testing.T) {
	c := newCollector()
	c.add(ip("192.0.2.10"), announce(t, "Shelf", "shelf.local.", "192.0.2.10", "id="+idA))
	c.add(ip("192.0.2.1"), announce(t, "Desk", "desk.local.", "192.0.2.10", "id="+idA))
	c.add(ip("192.0.2.11"), announce(t, "Lamp", "lamp.local.", "192.0.2.11", "id="+idB))
	if got := c.devices(quiet); len(got) != 2 || got[0].Name != "Desk" || got[1].Name != "Lamp" {
		t.Errorf("got %+v", got)
	}
}

func TestMissingRecordsAreAskedFor(t *testing.T) {
	c := newCollector()
	from := ip("192.0.2.10")
	name := "Desk." + service
	asks := func(want ...uint16) {
		t.Helper()
		var got []uint16
		for _, q := range c.questions() {
			got = append(got, q.Qtype)
		}
		if !slices.Equal(got, want) {
			t.Errorf("asks for %v, want %v", got, want)
		}
	}
	c.add(from, answer(t, service+" 4500 IN PTR "+name))
	asks(dns.TypePTR, dns.TypeSRV, dns.TypeTXT)
	c.add(from, answer(t, name+" 120 IN SRV 0 0 8080 desk.local."))
	asks(dns.TypePTR, dns.TypeA, dns.TypeTXT)
	c.add(from, answer(t, "desk.local. 120 IN A 192.0.2.99", "desk.local. 120 IN A 192.0.2.10", txt(name, "id="+idA)))
	asks(dns.TypePTR)
	if got := c.devices(quiet); len(got) != 1 || got[0].Address != from || got[0].Port != 8080 {
		t.Errorf("got %+v", got)
	}
	c.add(from, answer(t, service+" 0 IN PTR "+name)) // it says goodbye
	if got := c.devices(quiet); len(got) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestBadAnswers(t *testing.T) {
	from := ip("192.0.2.10")
	for name, m := range map[string]*dns.Msg{
		"no id":            announce(t, "Desk", "desk.local.", "192.0.2.10", "version=1"),
		"id too long":      announce(t, "Desk", "desk.local.", "192.0.2.10", "id="+idA+"0"),
		"id with a dash":   announce(t, "Desk", "desk.local.", "192.0.2.10", "id=0102a304-abc"),
		"id in upper case": announce(t, "Desk", "desk.local.", "192.0.2.10", "id=0102A3040ABC"),
		"multicast":        announce(t, "Desk", "desk.local.", "224.0.0.1", "id="+idA),
		"this computer":    announce(t, "Desk", "desk.local.", "127.0.0.1", "id="+idA),
		"port 0": answer(t, service+" 9 IN PTR Desk."+service, "Desk."+service+" 9 IN SRV 0 0 0 desk.local.",
			txt("Desk."+service, "id="+idA), "desk.local. 9 IN A 192.0.2.10"),
		"another service": answer(t, "_http._tcp.local. 9 IN PTR Desk._http._tcp.local.", "Desk._http._tcp.local. 9 IN SRV 0 0 80 desk.local.",
			txt("Desk._http._tcp.local.", "id="+idA), "desk.local. 9 IN A 192.0.2.10"),
		"nothing": new(dns.Msg),
	} {
		c := newCollector()
		c.add(from, m)
		if got := c.devices(quiet); len(got) != 0 || got == nil {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestFloodIsLimited(t *testing.T) {
	c := newCollector()
	for i := range 2 * maxInstances {
		c.add(ip("192.0.2.10"), announce(t, fmt.Sprintf("n%d", i), fmt.Sprintf("n%d.local.", i), "192.0.2.10", "id="+idA))
	}
	if len(c.instances) != maxInstances || len(c.addresses) != maxInstances {
		t.Errorf("keeps %d instances and %d addresses", len(c.instances), len(c.addresses))
	}
}

func FuzzAdd(f *testing.F) {
	m := announce(f, `Desk\ v1\.2`, "desk.local.", "192.0.2.10", "id="+idA, "version=1")
	data, err := m.Pack()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Fuzz(func(t *testing.T, data []byte) {
		m := new(dns.Msg)
		if m.Unpack(data) != nil {
			return
		}
		c := newCollector()
		c.add(ip("192.0.2.10"), m)
		if _, err := (&dns.Msg{Question: c.questions()}).Pack(); err != nil {
			t.Errorf("the next question: %v", err)
		}
		for _, d := range c.devices(quiet) {
			if !validID(d.ID) || !d.Address.Is4() || d.Port == 0 {
				t.Errorf("got %+v", d)
			}
		}
	})
}

func TestIsLocal(t *testing.T) {
	for host, want := range map[string]bool{
		"lumicore.local": true, "Lumicore-2.LOCAL.": true,
		"local": false, ".local": false, "a.b.local": false, "lumicore": false, "lumicore.lan": false, "192.0.2.10": false, "a.local..": false,
	} {
		if got := IsLocal(host); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
}

// fakeNetwork has a socket in the place of the multicast group. respond gets each question, with its number
// from 0, and returns the answers.
func fakeNetwork(t *testing.T, respond func(n int, q *dns.Msg) []*dns.Msg) *network {
	t.Helper()
	local := func() *net.UDPConn {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	group := local()
	go func() {
		buffer := make([]byte, 9000)
		for n := 0; ; n++ {
			size, from, err := group.ReadFromUDPAddrPort(buffer)
			if err != nil {
				return
			}
			q := new(dns.Msg)
			if err := q.Unpack(buffer[:size]); err != nil {
				t.Errorf("a bad question: %v", err)
				return
			}
			_, _ = group.WriteToUDPAddrPort([]byte("no DNS"), from)
			for _, m := range respond(n, q) {
				data, _ := m.Pack()
				_, _ = group.WriteToUDPAddrPort(data, from)
			}
		}
	}()
	return &network{
		group: group.LocalAddr().(*net.UDPAddr), conns: []*net.UDPConn{local()}, log: quiet,
		local: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
	}
}

func TestBrowse(t *testing.T) {
	n := fakeNetwork(t, func(n int, q *dns.Msg) []*dns.Msg {
		if q.Response || q.Question[0].Name != service || q.Question[0].Qtype != dns.TypePTR {
			t.Errorf("asked %v", q)
		}
		if n < 2 {
			return nil // the first two are lost
		}
		refused := announce(t, "Refused", "x.local.", "192.0.2.12", "id="+idB)
		refused.Rcode = dns.RcodeRefused
		question := announce(t, "Question", "x.local.", "192.0.2.12", "id="+idB)
		question.Response = false
		return []*dns.Msg{refused, question, announce(t, "Desk", "desk.local.", "192.0.2.10", "id="+idA)}
	})
	got, err := n.browse(t.Context(), Window, Longest)
	if err != nil || len(got) != 1 || got[0].ID != idA {
		t.Errorf("got %+v, %v", got, err)
	}
}

// The access point passes the questions on after the window. The second device answers a little later.
func TestLateAnswers(t *testing.T) {
	t.Parallel()
	n := fakeNetwork(t, func(n int, _ *dns.Msg) []*dns.Msg {
		switch n {
		case 2:
			return []*dns.Msg{announce(t, "Desk", "desk.local.", "192.0.2.10", "id="+idA)}
		case 3:
			return []*dns.Msg{announce(t, "Shelf", "shelf.local.", "192.0.2.11", "id="+idB)}
		}
		return nil
	})
	start := time.Now()
	got, err := n.browse(t.Context(), 2*pause, time.Minute)
	if err != nil || len(got) != 2 {
		t.Errorf("got %+v, %v", got, err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("goes on for %v after the first device", took)
	}
}

// With window and longest the same, as for --wait, a device is found that starts long after the first one.
func TestWaitsForTheWholeTime(t *testing.T) {
	t.Parallel()
	n := fakeNetwork(t, func(n int, _ *dns.Msg) []*dns.Msg {
		switch n {
		case 0:
			return []*dns.Msg{announce(t, "Desk", "desk.local.", "192.0.2.10", "id="+idA)}
		case 4:
			return []*dns.Msg{announce(t, "Shelf", "shelf.local.", "192.0.2.11", "id="+idB)}
		}
		return nil
	})
	const wait = 5*pause + pause/2
	start := time.Now()
	got, err := n.browse(t.Context(), wait, wait)
	if err != nil || len(got) != 2 {
		t.Errorf("got %+v, %v", got, err)
	}
	if took := time.Since(start); took < wait {
		t.Errorf("ends after %v", took)
	}
}

// The only device says goodbye within the window, and another one answers after it.
func TestLateAnswerAfterGoodbye(t *testing.T) {
	t.Parallel()
	n := fakeNetwork(t, func(n int, _ *dns.Msg) []*dns.Msg {
		switch n {
		case 0:
			return []*dns.Msg{announce(t, "Desk", "desk.local.", "192.0.2.10", "id="+idA)}
		case 2:
			return []*dns.Msg{answer(t, service+" 0 IN PTR Desk."+service)}
		case 3:
			return []*dns.Msg{announce(t, "Shelf", "shelf.local.", "192.0.2.11", "id="+idB)}
		}
		return nil
	})
	got, err := n.browse(t.Context(), 3*pause, time.Minute)
	if err != nil || len(got) != 1 || got[0].ID != idB {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestAnswersFromOutsideDoNotCount(t *testing.T) {
	n := fakeNetwork(t, func(int, *dns.Msg) []*dns.Msg {
		return []*dns.Msg{announce(t, "Desk", "desk.local.", "192.0.2.10", "id="+idA)}
	})
	n.local = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	if got, err := n.browse(t.Context(), 0, 200*time.Millisecond); err != nil || len(got) != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestBrowseIsStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	n := fakeNetwork(t, func(int, *dns.Msg) []*dns.Msg { cancel(); return nil })
	if _, err := n.browse(ctx, time.Minute, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestNothingCanBeSent(t *testing.T) {
	n := fakeNetwork(t, func(int, *dns.Msg) []*dns.Msg { return nil })
	n.close()
	var notSent *SendError
	if _, err := n.browse(t.Context(), time.Minute, time.Minute); !errors.As(err, &notSent) {
		t.Errorf("got %v", err)
	}
}

func TestLookup(t *testing.T) {
	respond := func(_ int, q *dns.Msg) []*dns.Msg {
		if q.Question[0].Name != "lumicore.local." || q.Question[0].Qtype != dns.TypeA {
			t.Errorf("asked %v", q)
		}
		return []*dns.Msg{
			answer(t, "other.local. 120 IN A 192.0.2.66"), answer(t, "lumicore.local. 0 IN A 192.0.2.67"),
			answer(t, "Lumicore.local. 9999 IN A 192.0.2.10"),
		}
	}
	address, ttl, err := fakeNetwork(t, respond).lookup(t.Context(), "lumicore.local")
	if err != nil || address != ip("192.0.2.10") || ttl != MaxTTL {
		t.Errorf("got %v, %v, %v", address, ttl, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	silent := fakeNetwork(t, func(int, *dns.Msg) []*dns.Msg { return nil })
	if _, _, err := silent.lookup(ctx, "lumicore.local"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
}
