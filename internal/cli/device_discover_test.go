package cli

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/discover"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
)

func found(id, name, address string, port uint16) discover.Device {
	return discover.Device{
		ID: id, Name: name, Host: "lumicore.local", Address: netip.MustParseAddr(address), Port: port,
		Version: "0.1.0", API: "/api/v1",
	}
}

func TestDeviceDiscover(t *testing.T) {
	s := newSession(t)
	s.devices = []discover.Device{
		found("0102a3040abc", "Lumicore", "192.0.2.10", 80),
		found("0102a3040def", "Lumicore", "192.0.2.11", 80),
		found("0102a3040fff", "Shelf v1.2", "192.0.2.12", 8080),
	}
	s.golden(nil, "device_discover", "device", "discover")
}

func TestDeviceDiscoverNothing(t *testing.T) {
	s := newSession(t)
	s.devices = []discover.Device{} // as Browse returns it
	s.golden(nil, "device_discover_nothing", "device", "discover")
}

func TestDeviceDiscoverWait(t *testing.T) {
	s := newSession(t)
	s.devices = []discover.Device{found("0102a3040abc", "Lumicore", "192.0.2.10", 80)}
	if r := s.must("device", "discover"); s.waited != 0 || !strings.Contains(r.err, "--wait 30s") {
		t.Errorf("waited %v, %s", s.waited, r.err)
	}
	if r := s.must("device", "discover", "--wait", "1m30s"); s.waited != 90*time.Second || !strings.Contains(r.err, "for 1m30s") || strings.Contains(r.err, "--wait") {
		t.Errorf("waited %v, %s", s.waited, r.err)
	}
	s.devices = nil
	if r := s.must("device", "discover", "--wait", "2m"); strings.Contains(r.err, "--wait") || !strings.Contains(r.err, "Try it again.") {
		t.Errorf("got %s", r.err)
	}
	for _, wrong := range []string{"", "0s", "-5s", "999ms", "10m1s", "10", "soon"} {
		s.fails(output.ExitUsage, "usage", "device", "discover", "--wait="+wrong)
	}
}

func TestDeviceDiscoverFails(t *testing.T) {
	s := newSession(t)
	s.browseErr = &discover.SendError{Err: errors.New("no route to host")}
	s.fails(output.ExitUnreachable, "unreachable", "device", "discover")
	if r := s.run("device", "discover"); !strings.Contains(r.err, "Local Network") {
		t.Errorf("no hint in %s", r.err)
	}
	s.browseErr = discover.ErrNoNetwork
	s.fails(output.ExitUnreachable, "unreachable", "device", "discover")
	s.browseErr = context.Canceled
	s.fails(output.ExitInterrupted, "interrupted", "device", "discover")
}

func TestDeviceDiscoverSameID(t *testing.T) {
	s := newSession(t)
	s.devices = []discover.Device{found("0102a3040abc", "a", "192.0.2.10", 80), found("0102a3040abc", "b", "192.0.2.66", 80)}
	if r := s.must("device", "discover"); !strings.Contains(r.err, "192.0.2.10 and 192.0.2.66 both say") {
		t.Errorf("no warning in %q", r.err)
	}
}

// The names come from anybody in the network, and the user copies the lines into a shell.
func TestDeviceDiscoverIsSafe(t *testing.T) {
	s := newSession(t)
	bad := found("0102a3040abc", "\x1b]0;x\a$(reboot); --host `x`\n", "192.0.2.10", 80)
	bad.Host, bad.Version, bad.API = "\x1b[2J.local", "\x1b[2J", "\x1b[2J"
	s.devices = []discover.Device{bad, found("0102a3040def", "灯", "192.0.2.11", 80), found("0102a3040fff", "--yes", "192.0.2.12", 80)}
	for _, args := range [][]string{{"device", "discover"}, {"device", "discover", "--json"}} {
		if r := s.must(args...); strings.ContainsAny(r.out+r.err, "\x1b\a") {
			t.Errorf("%v: control characters in %q", args, r.out)
		}
	}
	names := profileNames(s.devices)
	if want := "0-x-reboot-host-x lumicore yes"; strings.Join(names, " ") != want {
		t.Errorf("got %q, want %q", names, want)
	}
	for _, name := range names {
		if err := profile.CheckName(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestProfileNamesAreDifferent(t *testing.T) {
	long := strings.Repeat("x", 63)
	devices := []discover.Device{
		found("010000001abc", "Desk", "192.0.2.1", 80), found("020000001abc", "Desk", "192.0.2.2", 80),
		found("020000001abc", "Desk", "192.0.2.3", 80), found("020000001abc", "Desk", "192.0.2.4", 80),
		found("030000001abc", "Desk-1abc", "192.0.2.5", 80),
		found("040000001abc", long, "192.0.2.6", 80), found("050000001abc", long+"y", "192.0.2.7", 80),
	}
	x := strings.Repeat("x", 40)
	want := []string{"desk-1abc", "desk-020000001abc", "desk-020000001abc-2", "desk-020000001abc-3", "desk-1abc-1abc", x + "-1abc", x + "-050000001abc"}
	got := profileNames(devices)
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, name := range got {
		if err := profile.CheckName(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
