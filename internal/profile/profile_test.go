package profile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
)

const (
	deskToken = "desk0000desk0000desk0000desk0000"
	envToken  = "env00000env00000env00000env00000"
	fileToken = "file0000file0000file0000file0000"
)

func write(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func load(t *testing.T, text string) *File {
	t.Helper()
	f, err := Load(write(t, text))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

const example = `default = "desk"
[profiles.desk]
host = "lumicore.local"
token = "` + deskToken + `"
id = "0102a3040abc"
[profiles.shelf]
host = "192.0.2.40"
`

func TestChoose(t *testing.T) {
	f := load(t, example)
	desk := Target{Host: "lumicore.local", Token: deskToken, ID: "0102a3040abc", Profile: "desk"}
	shelf := Target{Host: "192.0.2.40", Profile: "shelf"}
	with := func(target Target, token api.Token) Target { target.Token = token; return target }
	tests := []struct {
		name   string
		choice Choice
		want   Target
	}{
		{"default", Choice{}, desk},
		{"--host first", Choice{HostFlag: "192.0.2.1", HostEnv: "x", ProfileEnv: "desk"}, Target{Host: "192.0.2.1"}},
		{"--profile before env", Choice{ProfileFlag: "shelf", HostEnv: "x", ProfileEnv: "desk"}, shelf},
		{"LUMICORE_HOST before LUMICORE_PROFILE", Choice{HostEnv: "192.0.2.1", ProfileEnv: "desk"}, Target{Host: "192.0.2.1"}},
		{"LUMICORE_PROFILE before default", Choice{ProfileEnv: "shelf"}, shelf},
		// The same address does not make it the same profile.
		{"no stored token for a host", Choice{HostFlag: "lumicore.local"}, Target{Host: "lumicore.local"}},
		{"no stored token for a host in env", Choice{HostEnv: "lumicore.local"}, Target{Host: "lumicore.local"}},
		{"token from env for a host", Choice{HostFlag: "192.0.2.1", TokenEnv: envToken}, Target{Host: "192.0.2.1", Token: envToken}},
		{"token from env before the default profile", Choice{TokenEnv: envToken}, with(desk, envToken)},
		{"token from env before LUMICORE_PROFILE", Choice{ProfileEnv: "desk", TokenEnv: envToken}, with(desk, envToken)},
		{"own token with --profile", Choice{ProfileFlag: "desk", TokenEnv: envToken}, desk},
		{"token from env if --profile has none", Choice{ProfileFlag: "shelf", TokenEnv: envToken}, with(shelf, envToken)},
		{"--token-file first", Choice{ProfileFlag: "desk", TokenEnv: envToken, TokenFile: fileToken}, with(desk, fileToken)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := f.Choose(test.choice)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Errorf("got %+v, want %+v (the tokens are %s)", got, test.want, map[bool]string{true: "the same", false: "different"}[got.Token == test.want.Token])
			}
		})
	}
}

func TestChooseErrors(t *testing.T) {
	tests := []struct {
		name, file, code string
		choice           Choice
	}{
		{"nothing", "", "no_host", Choice{}},
		{"both", example, "usage", Choice{HostFlag: "a", ProfileFlag: "desk"}},
		{"unknown --profile", example, "unknown_profile", Choice{ProfileFlag: "x", HostEnv: "a"}},
		{"unknown LUMICORE_PROFILE", example, "unknown_profile", Choice{ProfileEnv: "x"}},
		{"unknown default", `default = "x"`, "unknown_profile", Choice{}},
		{"bad host", "", "invalid_host", Choice{HostFlag: "https://x"}},
		{"bad token", "", "invalid_token", Choice{HostFlag: "x", TokenEnv: "secret secret"}},
	}
	for _, test := range tests {
		_, err := load(t, test.file).Choose(test.choice)
		var e *Error
		if !errors.As(err, &e) || e.Code != test.code || strings.Contains(e.Message+e.Hint, "secret") {
			t.Errorf("%s: got %v", test.name, err)
		}
	}
}

func TestDamagedFile(t *testing.T) {
	for _, text := range []string{
		"[profiles.a]\nhost = \"a\"\ntoken = " + deskToken,
		"[profiles.a]\nhost = \"a\"\ntoken = \"" + deskToken,
		"[profiles.a]\nhost = \"a\"\n" + deskToken,
		"[profiles.a]\nhost = \"a\"\ntoken = [\"" + deskToken + "\"]",
		"[profiles.a]\nhost = \"a\"\ntoken = \"" + deskToken + " x\"",
		"[profiles.a]\ntoken = \"" + deskToken + "\"",
		"default = 1", "profiles = 1", "[profiles]\na = 1",
	} {
		path := write(t, text)
		_, err := Load(path)
		if err == nil || strings.Contains(err.Error(), "desk0000") || !strings.Contains(err.Error(), path) {
			t.Errorf("%s\ngot %v", text, err)
		}
	}
}

func TestSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Put(Profile{Name: "a.b", Host: "a", Token: deskToken, ID: "0102a3040abc"})
	f.Put(Profile{Name: "b", Host: "b"})
	if err := f.SetDefault("a.b"); err != nil {
		t.Fatal(err)
	}
	if err := f.save(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, %v", info.Mode(), err)
		}
	}

	if f, err = Load(path); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.Get("a.b"); got != (Profile{"a.b", "a", deskToken, "0102a3040abc"}) || f.Default() != "a.b" {
		t.Errorf("got %+v, default %s", got, f.Default())
	}
	if err := f.Delete("a.b"); err != nil {
		t.Fatal(err)
	}
	if err := f.save(); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(text), deskToken) || strings.Contains(string(text), "default") {
		t.Errorf("after deleting: %s, %v", text, err)
	}
	files, _ := os.ReadDir(filepath.Dir(path))
	if len(files) != 1 {
		t.Errorf("left behind: %v", files)
	}
}

func TestSaveKeepsWhatItDoesNotKnow(t *testing.T) {
	f := load(t, "future = 1\n"+strings.Replace(example, "[profiles.desk]", "[profiles.desk]\nroom = \"x\"", 1))
	f.Put(Profile{Name: "new", Host: "a"})
	f.Put(Profile{Name: "desk", Host: "b"}) // also when it is replaced, but not the old token and id
	if err := f.save(); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(f.Path())
	for _, want := range []string{"future = 1", `room = "x"`} {
		if !strings.Contains(string(text), want) {
			t.Errorf("%s is missing", want)
		}
	}
	if strings.Contains(string(text), deskToken) || strings.Contains(string(text), "0102a3040abc") {
		t.Error("the old token or id is still there")
	}
}

func TestSaveThroughLink(t *testing.T) {
	target := write(t, example)
	link := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if _, err := Change(t.Context(), link, func(f *File) error { return f.Delete("desk") }); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
	if text, _ := os.ReadFile(target); strings.Contains(string(text), deskToken) {
		t.Error("the file behind it was not changed")
	}
}

func TestChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.toml")
	stale, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// Each reads the file again, so none is lost.
	var all sync.WaitGroup
	for i := range 20 {
		all.Go(func() {
			if _, err := Change(t.Context(), path, func(f *File) error { f.Put(Profile{Name: strconv.Itoa(i), Host: "a"}); return nil }); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	f, err := Load(path)
	if err != nil || len(f.Names()) != 20 || len(stale.Names()) != 0 {
		t.Errorf("got %v, %v", f.Names(), err)
	}

	failed := errors.New("no")
	if _, err := Change(t.Context(), path, func(f *File) error { _ = f.Delete("1"); return failed }); !errors.Is(err, failed) {
		t.Errorf("got %v", err)
	}
	if f, _ = Load(path); len(f.Names()) != 20 {
		t.Error("a failed change was written")
	}
}

func TestChangeWaitsForTheLock(t *testing.T) {
	path := write(t, example)
	unlock, err := lock(t.Context(), path+".lock")
	if err != nil {
		t.Fatal(err)
	}
	before := lockTimeout
	lockTimeout = 50 * time.Millisecond
	defer func() { lockTimeout = before }()
	if _, err := Change(t.Context(), path, func(*File) error { t.Error("it ran"); return nil }); err == nil {
		t.Error("no error")
	}
	unlock()
	if _, err := Change(t.Context(), path, func(*File) error { return nil }); err != nil {
		t.Error(err)
	}
}

func TestChangeIsCanceled(t *testing.T) {
	path := write(t, example)
	unlock, err := lock(t.Context(), path+".lock")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := Change(ctx, path, func(*File) error { t.Error("it ran"); return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("while waiting: got %v", err)
	}
	unlock()

	ctx, cancel = context.WithCancel(t.Context())
	if _, err := Change(ctx, path, func(f *File) error { cancel(); return f.Delete("desk") }); !errors.Is(err, context.Canceled) {
		t.Errorf("before saving: got %v", err)
	}
	if text, _ := os.ReadFile(path); string(text) != example {
		t.Errorf("the file was changed: %s", text)
	}
}

func TestExposed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no such modes")
	}
	path := write(t, example)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil || !f.Exposed {
		t.Fatalf("not noticed: %v", err)
	}
	if err := f.save(); err != nil {
		t.Fatal(err)
	}
	if f, err = Load(path); err != nil || f.Exposed {
		t.Errorf("still exposed: %v", err)
	}
}

func TestPath(t *testing.T) {
	absolute, err := filepath.Abs("x")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		goos string
		env  map[string]string
		want string
	}{
		{"linux", map[string]string{"HOME": "/h"}, filepath.Join("/h", ".config", "lumicore", "config.toml")},
		{"darwin", map[string]string{"HOME": "/h"}, filepath.Join("/h", ".config", "lumicore", "config.toml")},
		{"darwin", map[string]string{"HOME": "/h", "XDG_CONFIG_HOME": absolute}, filepath.Join(absolute, "lumicore", "config.toml")},
		{"linux", map[string]string{"HOME": "/h", "XDG_CONFIG_HOME": "x"}, filepath.Join("/h", ".config", "lumicore", "config.toml")},
		{"windows", map[string]string{"AppData": "/a", "XDG_CONFIG_HOME": absolute}, filepath.Join("/a", "lumicore", "config.toml")},
		{"linux", nil, ""},
		{"windows", nil, ""},
	}
	for _, test := range tests {
		got, err := pathFor(test.goos, func(name string) string { return test.env[name] })
		if got != test.want || (err == nil) != (test.want != "") {
			t.Errorf("%s %v: got %q, %v", test.goos, test.env, got, err)
		}
	}
}

func TestCheckName(t *testing.T) {
	for _, name := range []string{"desk", "Desk-2_a.b", "1"} {
		if err := CheckName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", "a b", "-a", "a\n", "ä", strings.Repeat("a", 65)} {
		if CheckName(name) == nil {
			t.Errorf("%q is accepted", name)
		}
	}
}
