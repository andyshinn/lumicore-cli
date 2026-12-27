package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
)

// tokenFile makes a file for --token-file.
func (s *session) tokenFile(token string) string {
	s.t.Helper()
	path := filepath.Join(s.folder, "token")
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		s.t.Fatal(err)
	}
	return path
}

func TestProfiles(t *testing.T) {
	d := apitest.New(t)
	s := newSession(t)
	s.golden(d, "profile_list_empty", "profile", "list")
	r := s.must("profile", "add", "desk", "--host", "http://"+d.Host()+"/", "--token-file", s.tokenFile(apitest.Token))
	if !strings.Contains(r.err, "plain HTTP") {
		t.Errorf("no word about HTTP: %s", r.err)
	}
	if text := s.readConfig(); !strings.Contains(text, apitest.Token) || !strings.Contains(text, "0102a3040abc") {
		t.Errorf("stored: %s", text)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(s.configFile()); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, %v", info.Mode(), err)
		}
	}
	s.fails(output.ExitUsage, "no_host", "state", "get") // adding one is not choosing it
	s.must("state", "get", "--profile", "desk")

	s.must("profile", "add", "shelf", "--host", d.Host())
	s.golden(d, "profile_use", "profile", "use", "desk")
	s.golden(d, "profile_list", "profile", "list")
	s.must("state", "get")

	s.fails(output.ExitUsage, "confirmation_needed", "profile", "delete", "desk")
	s.fails(output.ExitUsage, "unknown_profile", "profile", "delete", "nope", "--yes")
	s.fails(output.ExitUsage, "unknown_profile", "profile", "use", "nope")
	if r := s.must("profile", "delete", "desk", "--yes"); !strings.Contains(r.out, "no default now") {
		t.Errorf("got %s", r.out)
	}
	if text := s.readConfig(); strings.Contains(text, apitest.Token) || !strings.Contains(text, "shelf") {
		t.Errorf("after deleting: %s", text)
	}
}

func TestProfileAddChecksFirst(t *testing.T) {
	d := apitest.New(t)
	s := newSession(t)
	s.fails(output.ExitToken, "unauthorized", "profile", "add", "a", "--host", d.Host(), "--token-file", s.tokenFile("0123456789abcdef0123456789abcdef"))
	s.fails(output.ExitUsage, "usage", "profile", "add", "a")
	s.fails(output.ExitUsage, "usage", "profile", "add", "a", "--profile", "b", "--host", d.Host())
	s.fails(output.ExitUsage, "usage", "profile", "add", "a", "--host", "https://x")
	s.fails(output.ExitUsage, "invalid_name", "profile", "add", "a b", "--host", d.Host())
	d.Next(apitest.Answer(200, nil, "<html>"))
	s.fails(output.ExitError, "bad_answer", "profile", "add", "a", "--host", d.Host())
	d.Stop()
	s.fails(output.ExitUnreachable, "unreachable", "profile", "add", "a", "--host", d.Host())
	if text := s.readConfig(); text != "" {
		t.Errorf("something was stored: %s", text)
	}
}

func TestProfileChangedMeanwhile(t *testing.T) {
	d := apitest.New(t)
	const desk = "[profiles.desk]\nhost = \"a\"\n"
	const other = "[profiles.other]\nhost = \"b\"\n"
	for name, test := range map[string]struct{ before, during, code string }{
		"another one was added":   {"", other, ""},
		"it was added":            {"", desk, "profile_changed"},
		"it was deleted":          {desk + other, other, "profile_changed"},
		"another one was deleted": {desk + other, desk, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSession(t)
			s.writeConfig(test.before)
			d.Next(func(http.ResponseWriter, apitest.Request) bool { s.writeConfig(test.during); return false })
			args := []string{"profile", "add", "desk", "--host", d.Host(), "--yes"}
			if test.code != "" {
				s.fails(output.ExitError, test.code, args...)
				if got := s.readConfig(); got != test.during {
					t.Errorf("stored: %s", got)
				}
				return
			}
			s.must(args...)
			if got, want := strings.Contains(s.readConfig(), "profiles.other"), strings.Contains(test.during, "other"); got != want {
				t.Errorf("stored: %s", s.readConfig())
			}
		})
	}
}

func TestProfileDeleteIsInterrupted(t *testing.T) {
	s := newSession(t)
	const before = "[profiles.desk]\nhost = \"a\"\n"
	s.writeConfig(before)
	path, err := filepath.EvalSymlinks(s.configFile())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	exit := make(chan int, 1)
	// The other process, which has the lock while this one gets Ctrl-C.
	_, err = profile.Change(t.Context(), path, func(*profile.File) error {
		go func() {
			var out, err bytes.Buffer
			exit <- Main(ctx, []string{"profile", "delete", "desk", "--yes"}, s.streams(&out, &err))
		}()
		time.Sleep(100 * time.Millisecond)
		cancel()
		if got := <-exit; got != output.ExitInterrupted {
			t.Errorf("exit code %d", got)
		}
		return errors.New("change nothing")
	})
	if err == nil || s.readConfig() != before {
		t.Errorf("got %v, and the file is %s", err, s.readConfig())
	}
}

func TestProfileAddIgnoresTheEnvironment(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.env["LUMICORE_TOKEN"] = apitest.Token
	s.fails(output.ExitUsage, "usage", "profile", "add", "a")
	s.must("profile", "add", "a", "--host", d.Host())
	if strings.Contains(s.readConfig(), "token") {
		t.Error("LUMICORE_TOKEN was stored")
	}
	for _, r := range d.Requests() {
		if r.Header.Get("Authorization") != "" {
			t.Error("LUMICORE_TOKEN was sent")
		}
	}
}

func TestProfileAddAsks(t *testing.T) {
	d := apitest.New(t)
	s := newSession(t)
	s.terminal, s.secret = true, apitest.Token
	r := s.must("profile", "add", "a", "--host", d.Host())
	if !strings.Contains(r.err, "Token of the device") || !strings.Contains(s.readConfig(), apitest.Token) {
		t.Errorf("got %+v", r)
	}

	// Replacing it asks too.
	s.secret, s.input = "", "n\n"
	if r := s.run("profile", "add", "a", "--host", d.Host()); r.exit != output.ExitError || !strings.Contains(s.readConfig(), apitest.Token) {
		t.Errorf("got %+v", r)
	}
	s.input = "y\n"
	s.must("profile", "add", "a", "--host", d.Host())
	if strings.Contains(s.readConfig(), "token") {
		t.Error("the token is still there")
	}
}

func TestExposedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no such modes")
	}
	s := newSession(t)
	s.writeConfig("")
	if err := os.Chmod(s.configFile(), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := s.must("profile", "list"); !strings.Contains(r.err, "warning: other users") {
		t.Errorf("no warning: %q", r.err)
	}
}

func TestDamagedConfig(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.writeConfig("[profiles.a]\nhost = \"a\"\ntoken = " + apitest.Token)
	s.must("state", "get") // does not need it
	s.fails(output.ExitError, "error", "profile", "list")
}
