package cli

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

const (
	goodScript    = "effect { name = \"Test\", version = 1 }\n"
	refusedScript = "effect {\n-- refused: 2: unexpected symbol near '-'\n"
	failingScript = "effect { name = \"Test\", version = 1 }\n-- fails: 5: attempt to call a nil value (global 'x')\n"
)

// withToken is a session with the token, in a folder of its own.
func withToken(t *testing.T, d *apitest.Device) *session {
	t.Helper()
	s := on(t, d)
	s.env["LUMICORE_TOKEN"] = apitest.Token
	t.Chdir(t.TempDir())
	return s
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func count(d *apitest.Device, method, path string) int {
	n := 0
	for _, r := range d.Requests() {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

// inTestdata makes compare find its files although the test has changed the folder.
func inTestdata(t *testing.T) func() {
	t.Helper()
	home, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return func() { t.Chdir(home) }
}

func TestEffectPush(t *testing.T) {
	d := apitest.New(t)
	s := withToken(t, d)
	writeFile(t, "fire2.lua", goodScript)
	if r := s.must("effect", "push", "fire2.lua"); r.out != "Stored fire2: Test\n" {
		t.Errorf("got %q", r.out)
	}
	if r := s.must("effect", "push", "fire2.lua"); !strings.Contains(r.out, "nothing was sent") {
		t.Errorf("got %q", r.out)
	}
	if n := count(d, http.MethodPut, "/effects/fire2"); n != 1 {
		t.Errorf("sent %d times", n)
	}
	r := s.must("effect", "push", "fire2.lua", "--slug", "other", "--json")
	if !strings.Contains(r.out, `"slug": "other"`) || !strings.Contains(r.out, apitest.ScriptHash(goodScript)) {
		t.Errorf("got %s", r.out)
	}
}

func TestEffectPushRefused(t *testing.T) {
	d := apitest.New(t)
	s := withToken(t, d)
	if err := os.Mkdir("dir", 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("dir", "bad.lua")
	writeFile(t, path, refusedScript)
	r := s.run("effect", "push", path)
	if want := path + ":2: unexpected symbol near '-'\n"; r.exit != output.ExitRefused || r.err != want || r.out != "" {
		t.Errorf("got %+v, want %q", r, want)
	}
	r = s.fails(output.ExitRefused, "script_error", "effect", "push", path)
	if !strings.Contains(r.err, `"line":2`) {
		t.Errorf("got %s", r.err)
	}
	s.fails(output.ExitRefused, "builtin", "effect", "push", path, "--slug", "fire")
	s.fails(output.ExitRefused, "invalid_slug", "effect", "push", path, "--slug", "A b")
	s.fails(output.ExitError, "error", "effect", "push", "missing.lua")
	writeFile(t, "big.lua", strings.Repeat("-", 8001))
	s.fails(output.ExitRefused, "body_too_large", "effect", "push", "big.lua")
	writeFile(t, "huge.lua", strings.Repeat("-", 1<<20))
	s.fails(output.ExitUsage, "usage", "effect", "push", "huge.lua")

	delete(s.env, "LUMICORE_TOKEN")
	before := len(d.Requests())
	s.fails(output.ExitToken, "no_token", "effect", "push", path)
	s.fails(output.ExitToken, "no_token", "effect", "delete", "x")
	s.fails(output.ExitToken, "no_token", "effect", "dev", path)
	if len(d.Requests()) != before {
		t.Error("something was sent without the token")
	}
}

func TestEffectPushReplacesADamagedOne(t *testing.T) {
	d := apitest.New(t)
	d.Scripts = append(d.Scripts, apitest.Script{Slug: "x", Damaged: true})
	s := withToken(t, d)
	writeFile(t, "x.lua", goodScript)
	s.must("effect", "push", "x.lua")
}

func TestEffectPull(t *testing.T) {
	d := apitest.New(t)
	source := "-- \ttab\r\n\x1b[31m\xff no end"
	d.Scripts = append(d.Scripts, apitest.Script{Slug: "raw", Source: source})
	s := withToken(t, d)
	if r := s.must("effect", "pull", "raw"); r.out != source {
		t.Errorf("got %q", r.out)
	}
	s.fails(output.ExitError, "not_utf8", "effect", "pull", "raw")
	s.fails(output.ExitRefused, "not_found", "effect", "pull", "nope")
	s.fails(output.ExitRefused, "not_found", "effect", "pull", "../info")

	s.must("effect", "pull", "raw", "-o", "raw.lua")
	s.must("effect", "pull", "raw", "-o", "raw.lua") // the same, so nobody is asked
	s.fails(output.ExitUsage, "confirmation_needed", "effect", "pull", "fire", "-o", "raw.lua")
	if got, _ := os.ReadFile("raw.lua"); string(got) != source {
		t.Errorf("the file has %q", got)
	}
	s.must("effect", "pull", "fire", "-o", "raw.lua", "--yes")
	if got, _ := os.ReadFile("raw.lua"); string(got) != d.Scripts[0].Source {
		t.Errorf("the file has %q", got)
	}
}

func TestEffectDelete(t *testing.T) {
	d := apitest.New(t)
	d.Scripts = append(d.Scripts, apitest.Script{Slug: "x", Source: goodScript})
	s := withToken(t, d)
	s.fails(output.ExitUsage, "confirmation_needed", "effect", "delete", "x")
	if len(d.Requests()) != 0 {
		t.Error("something was sent")
	}
	s.must("effect", "delete", "x", "--yes")
	s.fails(output.ExitRefused, "not_found", "effect", "delete", "x", "--yes")
	s.fails(output.ExitRefused, "builtin", "effect", "delete", "fire", "--yes")
}

func TestEffectFilesGolden(t *testing.T) {
	back := inTestdata(t)
	d := apitest.New(t)
	s := withToken(t, d)
	writeFile(t, "fire2.lua", goodScript)
	s.must("effect", "push", "fire2.lua")
	back()
	s.golden(d, "effect_pull", "effect", "pull", "fire2")
	s.golden(d, "effect_pull_missing", "effect", "pull", "nope")
}

func TestReplaceFileKeepsTheOldOneOnFailure(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "x.lua")
	writeFile(t, path, "old")
	full := errors.New("disk full")
	err := replaceFile(path, func(w io.Writer) error {
		_, _ = io.WriteString(w, "ne")
		return full
	})
	if got, _ := os.ReadFile(path); !errors.Is(err, full) || string(got) != "old" {
		t.Errorf("got %v, and the file has %q", err, got)
	}
	if files, _ := os.ReadDir(folder); len(files) != 1 {
		t.Errorf("something is left: %v", files)
	}
	if err := replaceFile(path, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if got, _ := os.ReadFile(path); err != nil || string(got) != "new" || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("the file has %q and %v", got, info.Mode())
	}
}
