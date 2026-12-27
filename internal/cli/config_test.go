package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// tokenSession is on with the token of the device. Unlike withToken it stays in this folder, with the golden files.
func tokenSession(t *testing.T, d *apitest.Device) *session {
	t.Helper()
	s := on(t, d)
	s.env["LUMICORE_TOKEN"] = apitest.Token
	return s
}

func configOf(d *apitest.Device) (config apitest.Config) {
	d.Update(func(d *apitest.Device) { config = d.Config })
	return config
}

func TestConfigGet(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.golden(d, "config_get", "config", "get")
	s.golden(d, "config_get_key", "config", "get", "led_count")
	s.golden(d, "config_get_relays", "config", "get", "relays")
	if got := s.must("config", "get", "hostname").out; got != "lumicore\n" {
		t.Errorf("got %q", got)
	}
	s.golden(d, "config_get_unknown", "config", "get", "leds")
}

func TestConfigNeedsAnETag(t *testing.T) {
	d := apitest.New(t)
	text, _ := json.Marshal(d.Config)
	d.Next(apitest.Answer(200, nil, string(text)))
	tokenSession(t, d).fails(output.ExitError, "bad_answer", "config", "set", "led_count=1")
}

func TestConfigSet(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	s.golden(d, "config_set", "config", "set", "led_count=30", "device_name=a = 1", "mdns_enabled=false", "clock_pin=-1")
	c := configOf(d)
	if c.LEDCount != 30 || c.DeviceName != "a = 1" || c.MDNSEnabled || len(c.Relays) != 1 {
		t.Errorf("the config is %+v", c)
	}
	s.golden(d, "config_set_at_once", "config", "set", "led_count=60", "device_name=Lumicore", "mdns_enabled=true", "brightness_factor=50")
	s.must("config", "set", "device_name=true") // stays a string
	if c := configOf(d); c.DeviceName != "true" {
		t.Errorf("the name is %q", c.DeviceName)
	}
}

func TestConfigSetRefused(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	for _, args := range [][]string{
		{}, {"led_count"}, {"=1"}, {"led_count=1", "led_count=2"}, {"leds=1"}, {"led_count=x"}, {"led_count="}, {"led_count=1 2"},
		{"led_count=\"1\""}, {"mdns_enabled=1"}, {"relays=[]"},
	} {
		s.fails(output.ExitUsage, "usage", append([]string{"config", "set"}, args...)...)
	}
	if n := count(d, "PUT", "/config"); n != 0 {
		t.Errorf("%d changes were sent", n)
	}
	s.golden(d, "config_set_refused", "config", "set", "led_count=30", "data_pin=6")
	if configOf(d).LEDCount != 60 {
		t.Error("a refused change was made")
	}
	on(t, d).fails(output.ExitToken, "no_token", "config", "set", "led_count=1")
}

// Someone else saves a config after this command has read it.
func TestConfigConflict(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(s.must("config", "get", "--json").out), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, args := range [][]string{{"config", "set", "led_count=30"}, {"config", "apply", file}} {
		meanwhile := func(d *apitest.Device) { d.Config.CurrentLimitMA = 900 + i }
		at(d, "PUT", "/config", thenChange(d, meanwhile))
		s.fails(output.ExitConflict, "config_changed", args...)
		if c := configOf(d); c.LEDCount != 60 || c.CurrentLimitMA != 900+i {
			t.Errorf("%v: the config is %+v", args, c)
		}
	}
}

func TestConfigSetRestart(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	s.golden(d, "config_set_restart", "config", "set", "led_count=30", "--restart")
	if n := count(d, "POST", "/restart"); n != 1 { // the second one changed nothing
		t.Errorf("%d restarts", n)
	}
	d.Update(func(d *apitest.Device) { d.Info.Firmware.Confirmed = false })
	r := s.fails(output.ExitRefused, "not_confirmed", "config", "set", "led_count=31", "--restart")
	if !strings.Contains(r.err, "the config was saved, but the restart failed") {
		t.Error(r.err)
	}
}

func TestConfigApply(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	s.input = s.must("config", "get", "--json").out
	if r := s.must("config", "apply", "-"); !strings.Contains(r.err, "No differences") {
		t.Error(r.err)
	}
	s.input = strings.Replace(s.input, `"led_count": 60`, `"led_count": 30`, 1)
	s.input = strings.Replace(s.input, `"pin": 12`, `"pin": 13.0e0`, 1)
	s.input = strings.Replace(s.input, `"current_limit_ma": 400`, `"current_limit_ma": 4e2`, 1) // the same
	s.input = strings.Replace(s.input, `"white_position": "auto",`, ``, 1)
	before := count(d, "PUT", "/config")
	s.golden(d, "config_apply_dry_run", "config", "apply", "-", "--dry-run")
	if count(d, "PUT", "/config") != before {
		t.Error("--dry-run sent the config")
	}
	s.input = strings.NewReplacer("13.0e0", "13", "4e2", "400").Replace(s.input)
	s.golden(d, "config_apply", "config", "apply", "-")
	if c := configOf(d); c.LEDCount != 30 || c.Relays[0].Pin != 13 {
		t.Errorf("the config is %+v", c)
	}
	s.input = strings.Replace(s.input, `"pin": 13`, `"pin": 6`, 1)
	s.golden(d, "config_apply_refused", "config", "apply", "-")
	// Without the token, a look is possible.
	noToken := on(t, d)
	noToken.input = s.input
	noToken.must("config", "apply", "-", "--dry-run")
	noToken.fails(output.ExitToken, "no_token", "config", "apply", "-")
}

func TestConfigApplyBadFile(t *testing.T) {
	d := apitest.New(t)
	s := tokenSession(t, d)
	for text, want := range map[string]string{
		"":                       "no JSON",
		"[]":                     "not a JSON object",
		"{\n\"a\": 1,\n}":        "line 3",
		"{\"a\": 1, \"a\": 2}":   "duplicate",
		"{\"a\": 1} {}":          "more after",
		strings.Repeat(" ", 1e5): "too long",
	} {
		s.input = text
		if r := s.fails(output.ExitUsage, "invalid_config", "config", "apply", "-"); !strings.Contains(r.err, want) {
			t.Errorf("%.20q: %s", text, r.err)
		}
	}
	s.fails(output.ExitUsage, "usage", "config", "apply", "-", "--token-file", "-")
	s.fails(output.ExitUsage, "usage", "config", "apply", "-", "--dry-run", "--restart")
	if len(d.Requests()) != 0 {
		t.Error("something was sent")
	}
	s.fails(output.ExitError, "error", "config", "apply", filepath.Join(t.TempDir(), "none"))
}

// editing is a session in a terminal, whose user makes each of the edits when the editor opens.
func editing(t *testing.T, d *apitest.Device, edits ...func(string) string) *session {
	t.Helper()
	s := tokenSession(t, d)
	s.terminal = true
	folder := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, folder)
	}
	s.edit = func(text string) string {
		if len(edits) == 0 {
			t.Fatal("the editor opened again")
		}
		edit := edits[0]
		edits = edits[1:]
		return edit(text)
	}
	t.Cleanup(func() {
		if len(edits) != 0 {
			t.Errorf("the editor did not open for %d edits", len(edits))
		}
	})
	return s
}

func replaceText(old, new string) func(string) string {
	return func(text string) string { return strings.Replace(text, old, new, 1) }
}

func unchanged(text string) string { return text }

var keptPath = regexp.MustCompile(`Your text is in (\S+)`)

func kept(t *testing.T, r result) string {
	t.Helper()
	found := keptPath.FindStringSubmatch(r.err)
	if found == nil {
		t.Fatalf("no path in %q", r.err)
	}
	text, err := os.ReadFile(found[1])
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func filesLeft(t *testing.T) int {
	t.Helper()
	files, err := os.ReadDir(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

func TestConfigEdit(t *testing.T) {
	d := apitest.New(t)
	r := editing(t, d, func(text string) string {
		if !strings.HasPrefix(text, "// Save and close") {
			t.Errorf("the text is %s", text)
		}
		return strings.ReplaceAll(replaceText(`"led_count": 60`, `"led_count": 30`)(text), "\n", "\r\n")
	}).must("config", "edit")
	if configOf(d).LEDCount != 30 || !strings.Contains(r.out, "Saved.") || filesLeft(t) != 0 {
		t.Errorf("got %+v, %d files left", r, filesLeft(t))
	}
	r = editing(t, d, unchanged).must("config", "edit")
	if r.out != "Nothing was changed\n" || count(d, "PUT", "/config") != 1 || filesLeft(t) != 0 {
		t.Errorf("got %+v", r)
	}
}

func TestConfigEditOpensAgain(t *testing.T) {
	d := apitest.New(t)
	see := func(want string, next func(string) string) func(string) string {
		return func(text string) string {
			first, _, _ := strings.Cut(text, "\n")
			if !strings.HasPrefix(first, "// Not saved. ") || !strings.Contains(first, want) || strings.Count(text, "//") != 1 {
				t.Errorf("the text is %s, want %s", text, want)
			}
			return next(text)
		}
	}
	editing(t, d,
		replaceText(`"led_count": 60`, `"led_count": 0`),
		see("led_count: must be from 1 to 1000", replaceText(`"led_count": 0,`, `"led_count": 0`)),
		see("is not valid JSON", replaceText(`"led_count": 0`, `"led_count": 20,`)),
	).must("config", "edit")
	if configOf(d).LEDCount != 20 {
		t.Errorf("the config is %+v", configOf(d))
	}

	s := editing(t, d, replaceText(`"led_count": 20`, `"led_count": 0`), unchanged)
	r := s.run("config", "edit")
	if r.exit != output.ExitRefused || !strings.Contains(r.err, "led_count: must be") || !strings.Contains(kept(t, r), `"led_count": 0`) {
		t.Errorf("got %+v", r)
	}
	// What was kept can be sent, with its comment.
	path := keptPath.FindStringSubmatch(r.err)[1]
	s.fails(output.ExitRefused, "out_of_range", "config", "apply", path)
}

func TestConfigEditConflict(t *testing.T) {
	d := apitest.New(t)
	s := editing(t, d, func(text string) string {
		d.Update(func(d *apitest.Device) { d.Config.LEDCount = 99 })
		return replaceText(`"led_count": 60`, `"led_count": 30`)(text)
	})
	r := s.run("config", "edit")
	if r.exit != output.ExitConflict || !strings.Contains(kept(t, r), `"led_count": 30`) || configOf(d).LEDCount != 99 {
		t.Errorf("got %+v", r)
	}
	d.Stop()
}

// While the user edits, another device gets the address.
func TestConfigEditOtherDevice(t *testing.T) {
	d := apitest.New(t)
	before := 0
	s := editing(t, d, func(text string) string {
		d.Update(func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
		before = len(d.Requests())
		return replaceText(`"led_count": 60`, `"led_count": 30`)(text)
	})
	r := s.run("config", "edit")
	if !strings.Contains(r.err, "is device ffffffffffff") || !strings.Contains(kept(t, r), `"led_count": 30`) || configOf(d).LEDCount != 60 {
		t.Errorf("got %+v", r)
	}
	for _, r := range d.Requests()[before:] {
		if r.Header.Get("Authorization") != "" {
			t.Error("the other device got the token")
		}
	}
}

func TestConfigSaveWithoutETag(t *testing.T) {
	d := apitest.New(t)
	for _, body := range []string{`{"config":{},"restart_required":true}`, `{`} {
		at(d, "PUT", "/config", apitest.Answer(200, nil, body))
		r := tokenSession(t, d).fails(output.ExitError, "bad_answer", "config", "set", "led_count=30", "--restart")
		if !strings.Contains(r.err, "The change may have been made") || count(d, "POST", "/restart") != 0 {
			t.Errorf("got %s", r.err)
		}
	}
}

// The text of the user stays complete if there is no room for a new one.
func TestEditorFileIsReplacedAtOnce(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("a folder cannot be made read-only here")
	}
	folder := t.TempDir()
	file := editorFile{filepath.Join(folder, "config.json")}
	if err := os.WriteFile(file.path, []byte("work"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	if err := file.write("x", []byte("new")); err == nil {
		t.Error("it was written in place")
	}
	if text, err := os.ReadFile(file.path); string(text) != "work" {
		t.Errorf("got %q, %v", text, err)
	}
}

func TestWindowsEditor(t *testing.T) {
	exists := func(name string) bool { return name == `C:\Program Files\Ed\ed.exe` }
	for command, want := range map[string][]string{
		"":                              {"notepad"},
		`""`:                            {"notepad"},
		"code --wait":                   {"code", "--wait"},
		" code\t --wait ":               {"code", "--wait"},
		`C:\Program Files\Ed\ed.exe`:    {`C:\Program Files\Ed\ed.exe`},
		`"C:\Program Files\Ed\ed.exe"`:  {`C:\Program Files\Ed\ed.exe`},
		`"C:\Program Files\x\x.exe" -w`: {`C:\Program Files\x\x.exe`, "-w"},
		`x.exe --dir="C:\a b\" "" -n`:   {"x.exe", `--dir=C:\a b\`, "", "-n"},
	} {
		if got := windowsEditor(command, exists); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", command, got, want)
		}
	}
}

func TestConfigEditNeeds(t *testing.T) {
	d := apitest.New(t)
	tokenSession(t, d).fails(output.ExitUsage, "usage", "config", "edit") // no terminal, and JSON
	s := editing(t, d)
	s.env["LUMICORE_TOKEN"] = "wrong"
	if r := s.run("config", "edit"); r.exit != output.ExitToken { // before the editor opens
		t.Errorf("got %+v", r)
	}
}

func TestRunEditor(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no shell")
	}
	path := filepath.Join(t.TempDir(), "a b.json")
	for _, name := range []string{"EDITOR", "VISUAL"} {
		s := newSession(t)
		s.env["VISUAL"] = " \t"
		s.env["EDITOR"] = "false"
		s.env[name] = "printf '%s' '" + name + " x' >"
		env := s.streams(&bytes.Buffer{}, &bytes.Buffer{})
		if err := runEditor(env, path); err != nil {
			t.Fatal(err)
		}
		if text, _ := os.ReadFile(path); string(text) != name+" x" {
			t.Errorf("got %q", text)
		}
	}
	s := newSession(t)
	s.env["EDITOR"] = "false"
	if err := runEditor(s.streams(&bytes.Buffer{}, &bytes.Buffer{}), path); err == nil {
		t.Error("a failed editor is no error")
	}
}
