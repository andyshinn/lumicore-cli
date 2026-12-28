package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/discover"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/release"
)

var update = flag.Bool("update", false, "write the golden files")

// session runs commands like a user with their own config file, away from the real one.
type session struct {
	t      *testing.T
	folder string
	env    map[string]string

	terminal bool   // all three streams are terminals
	input    string // stdin of the next command
	secret   string // what is typed for a hidden question
	usb      USB    // from board()

	clock     *Clock // of the device, so that nothing waits for real. nil: the real one
	releases  *release.Source
	edit      func(text string) string // what the user does in the editor
	devices   []discover.Device        // what is in the network
	browseErr error
	waited    time.Duration // for devices
}

func newSession(t *testing.T) *session {
	t.Helper()
	folder := t.TempDir()
	return &session{t: t, folder: folder, env: map[string]string{"XDG_CONFIG_HOME": folder, "AppData": folder}}
}

// on is a session that uses a device through LUMICORE_HOST.
func on(t *testing.T, d *apitest.Device) *session {
	t.Helper()
	s := newSession(t)
	s.env["LUMICORE_HOST"] = d.Host()
	s.clock = clockOf(d)
	return s
}

// clockOf is a clock that moves that of the device.
func clockOf(d *apitest.Device) *Clock {
	now := time.Now()
	return &Clock{
		Now: func() time.Time { return now },
		Wait: func(ctx context.Context, pause time.Duration) error {
			now = now.Add(pause)
			d.Advance(pause)
			return ctx.Err()
		},
	}
}

func (s *session) configFile() string { return filepath.Join(s.folder, "lumicore", "config.toml") }

func (s *session) writeConfig(text string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.configFile()), 0o700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.configFile(), []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) readConfig() string {
	s.t.Helper()
	text, err := os.ReadFile(s.configFile())
	if err != nil && !os.IsNotExist(err) {
		s.t.Fatal(err)
	}
	return string(text)
}

// at lets a fault answer the first request for a path, and nothing before it.
func at(d *apitest.Device, method, path string, fault apitest.Fault) {
	d.Update(func(d *apitest.Device) { d.ClearFaults() })
	done := false
	for range 20 {
		d.Next(func(w http.ResponseWriter, r apitest.Request) bool {
			if done || r.Method != method || r.Path != path {
				return false
			}
			done = true
			return fault(w, r)
		})
	}
}

type result struct {
	exit     int
	out, err string
}

func (s *session) streams(out, err *bytes.Buffer) Env {
	return Env{
		Version: "1.2.3",
		Commit:  "0123456789abcdef0123456789abcdef01234567",
		Date:    "2027-01-02T03:04:05Z",
		Getenv:  func(name string) string { return s.env[name] },
		USB:     s.usb,
		Clock:   s.clock, Releases: s.releases,
		Edit: func(_ Env, path string) error {
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(path, []byte(s.edit(string(text))), 0o600)
		},
		OS: "darwin", // for the golden files, on each system
		Browse: func(_ context.Context, wait time.Duration, _ discover.Log) ([]discover.Device, error) {
			s.waited = wait
			return s.devices, s.browseErr
		},
		Streams: output.Streams{
			In: strings.NewReader(s.input), Out: out, Err: err,
			InTerminal: s.terminal, OutTerminal: s.terminal, ErrTerminal: s.terminal, NoColor: true,
			ReadSecret: func(context.Context) (string, error) { return s.secret, nil },
		},
	}
}

// run runs one command. No command may ever show the token of the fake device, so this checks it.
func (s *session) run(args ...string) result {
	s.t.Helper()
	var out, err bytes.Buffer
	exit := Main(s.t.Context(), args, s.streams(&out, &err))
	if strings.Contains(out.String()+err.String(), apitest.Token) {
		s.t.Errorf("lumicore %s shows the token", strings.Join(args, " "))
	}
	return result{exit, out.String(), err.String()}
}

// must runs a command that has to succeed.
func (s *session) must(args ...string) result {
	s.t.Helper()
	r := s.run(args...)
	if r.exit != output.ExitOK {
		s.t.Fatalf("lumicore %s: exit code %d: %s", strings.Join(args, " "), r.exit, r.err)
	}
	return r
}

// fails runs a command that has to fail with an exit code, and an error with a code in JSON.
func (s *session) fails(exit int, code string, args ...string) result {
	s.t.Helper()
	r := s.run(append([]string{"--json"}, args...)...)
	if r.exit != exit || !strings.Contains(r.err, `{"error":{"code":"`+code+`"`) || r.out != "" {
		s.t.Errorf("lumicore %s: got %+v, want exit code %d and %s", strings.Join(args, " "), r, exit, code)
	}
	return r
}

// golden runs a command as text and with --json, and compares both with testdata/<name>.golden.
// "go test ./internal/cli -update" writes the files; read the differences before you commit them.
func (s *session) golden(d *apitest.Device, name string, args ...string) {
	s.t.Helper()
	var got strings.Builder
	for _, options := range [][]string{nil, {"--json"}} {
		all := append(args[:len(args):len(args)], options...)
		r := s.run(all...)
		got.WriteString("$ lumicore " + strings.Join(all, " ") + "\n" + r.out)
		if r.err != "" {
			got.WriteString("--- stderr\n" + r.err)
		}
		if r.exit != 0 {
			fmt.Fprintf(&got, "--- exit code %d\n", r.exit)
		}
	}
	text := got.String()
	if d != nil {
		text = strings.ReplaceAll(text, d.Host(), "192.0.2.10:8080") // usually of the same length, for tables
	}
	text = strings.ReplaceAll(text, runtime.GOOS+"/"+runtime.GOARCH, "OS/ARCH")
	compare(s.t, name, text)
}

func compare(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (make it with: go test ./internal/cli -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s is different. Got:\n%s\nwant:\n%s", path, got, want)
	}
}
