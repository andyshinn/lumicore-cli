package serial

import (
	"bytes"
	"regexp"
	"strings"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
)

// Event is what a device sends: a LogLine or a Packet.
type Event interface{ event() }

// LogLine is one line of the log, without its end. It prints with the token hidden.
type LogLine struct{ raw string }

// Packet is one of Improv.
type Packet struct {
	Type byte
	Data []byte
}

func (LogLine) event() {}
func (Packet) event()  {}

const (
	tokenLabel = "API token: " // a fixed format, §6 of the firmware's design
	hidden     = "[hidden]"
	maxLine    = 4096
	packetTime = time.Second // for a whole packet, which takes 25 ms
)

var (
	tokenFormat = regexp.MustCompile(`API token: ([0-9a-f]{32})$`)
	// Also without the label, which can be damaged. Nothing else in the log is that long.
	longHex = regexp.MustCompile(`[0-9a-fA-F]{24,}`)
)

// Token returns the token if this is the line with it. A damaged one is not taken.
func (l LogLine) Token() (api.Token, bool) {
	found := tokenFormat.FindStringSubmatch(l.raw)
	if found == nil {
		return "", false
	}
	return api.Token(found[1]), true
}

// String is the line without the token.
func (l LogLine) String() string {
	text := l.raw
	if before, _, found := strings.Cut(text, tokenLabel); found {
		text = before + tokenLabel + hidden
	}
	return longHex.ReplaceAllString(text, hidden)
}

// GoString hides it for %#v.
func (l LogLine) GoString() string { return l.String() }

// WithToken is the line as it came.
func (l LogLine) WithToken() string { return l.raw }

// splitter finds lines and packets in the bytes from a device. The firmware never sends a packet inside a line.
type splitter struct {
	buffer []byte
	skip   bool      // until the end of the line: its start is missing, or it was too long
	since  time.Time // when the packet at the start of the buffer began
}

func (s *splitter) restart() { *s = splitter{skip: true} }

func (s *splitter) push(data []byte, now time.Time) []Event {
	s.buffer = append(s.buffer, data...)
	var events []Event
	for {
		at := bytes.Index(s.buffer, []byte(improvHeader))
		if at < 0 {
			return s.lines(events)
		}
		if at > 0 {
			rest := bytes.Clone(s.buffer[at:])
			s.buffer = s.buffer[:at]
			events = s.lines(events)
			s.buffer, s.skip = rest, false // what is left of a line before a packet is not one
			s.since = time.Time{}
		}
		if s.since.IsZero() {
			s.since = now
		}
		packet, size := ParsePacket(s.buffer)
		switch {
		case size == 0 && now.Sub(s.since) < packetTime:
			return events // the rest is still to come
		case packet == nil:
			// Damaged. What follows the header is searched again, but as a part of a line.
			s.buffer, s.skip = s.buffer[len(improvHeader):], true
		default:
			events = append(events, *packet)
			s.buffer = s.buffer[size:]
			if len(s.buffer) > 0 && s.buffer[0] == '\n' {
				s.buffer = s.buffer[1:]
			}
		}
		s.since = time.Time{}
	}
}

// lines takes the complete lines out of the buffer.
func (s *splitter) lines(events []Event) []Event {
	for {
		end := bytes.IndexByte(s.buffer, '\n')
		if end < 0 && len(s.buffer) <= maxLine {
			return events
		}
		if end < 0 || end > maxLine {
			if !s.skip {
				events = append(events, LogLine{string(s.buffer[:maxLine])})
			}
			s.skip = true // its rest: a token that was cut would not be recognized there
			if end < 0 {
				s.buffer = s.buffer[:0]
				return events
			}
		}
		if text := bytes.TrimRight(s.buffer[:end], "\r"); !s.skip && len(text) > 0 {
			events = append(events, LogLine{string(text)})
		}
		s.skip = false
		s.buffer = s.buffer[end+1:]
	}
}
