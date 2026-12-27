package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/kong"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// commands returns the names of the built commands and of the stubs.
func commands(t *testing.T) (built, stubs []string) {
	t.Helper()
	parser, err := kong.New(&grammar{}, kong.Name("lumicore"), kong.PostBuild(hideStubs))
	if err != nil {
		t.Fatal(err)
	}
	for _, leaf := range parser.Model.Leaves(false) {
		name := strings.TrimPrefix(commandPath(leaf), "lumicore ")
		if leaf.Help == notBuilt {
			stubs = append(stubs, name)
		} else {
			built = append(built, name)
		}
	}
	return built, stubs
}

// The help of the program, the nouns and each command. The first two also have the aliases, which must not change.
func TestHelp(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	compare(t, "help/lumicore", newSession(t).must("--help").out)
	built, _ := commands(t)
	for _, name := range built {
		if noun, _, ok := strings.Cut(name, " "); ok {
			compare(t, "help/"+noun, newSession(t).must(noun, "--help").out)
		}
	}
	for _, name := range built {
		r := newSession(t).must(append(strings.Fields(name), "--help")...)
		compare(t, "help/"+strings.ReplaceAll(name, " ", "_"), r.out)
	}
}

// A noun without a verb, and the program without anything, show the help. So does "help".
func TestHelpWithoutVerb(t *testing.T) {
	t.Setenv("COLUMNS", "80")
	d := apitest.New(t)
	parser, err := kong.New(&grammar{}, kong.Name("lumicore"), kong.PostBuild(hideStubs))
	if err != nil {
		t.Fatal(err)
	}
	program := newSession(t).must("--help").out
	same := func(want string, args ...string) {
		t.Helper()
		if r := on(t, d).must(args...); r.out != want || r.err != "" {
			t.Errorf("%q: got %s%s, want %s", args, r.out, r.err, want)
		}
	}
	same(program)
	same(program, "help")
	same(program, "--json")
	nouns := 0
	for _, noun := range parser.Model.Children {
		if noun.Hidden || noun.Leaf() {
			continue
		}
		nouns++
		want := newSession(t).must(noun.Name, "--help").out
		same(want, noun.Name)
		same(want, noun.Name, "--debug")
		same(want, "help", noun.Name)
		for _, verb := range noun.Children {
			if !strings.Contains(want, "\n  "+noun.Name+" "+verb.Name) {
				t.Errorf("%s is not in the help of %s", verb.Name, noun.Name)
			}
			if strings.Contains(program, "\n  "+noun.Name+" "+verb.Name) {
				t.Errorf("%s %s is in the help of the program", noun.Name, verb.Name)
			}
			same(newSession(t).must(noun.Name, verb.Name, "--help").out, "help", noun.Name, verb.Name)
		}
	}
	if nouns < 5 {
		t.Errorf("only %d nouns", nouns)
	}
	if n := len(d.Requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

// An alias is short for one command only: nothing beside it has that name, that alias, or starts with it.
func TestAliases(t *testing.T) {
	parser, err := kong.New(&grammar{}, kong.Name("lumicore"), kong.PostBuild(hideStubs))
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	var check func(node *kong.Node, words []string)
	check = func(node *kong.Node, words []string) {
		for _, child := range node.Children {
			short := child.Name
			for _, alias := range child.Aliases {
				found++
				short = alias
				for _, other := range node.Children {
					if other == child {
						continue
					}
					for _, name := range append([]string{other.Name}, other.Aliases...) {
						if strings.HasPrefix(name, alias) {
							t.Errorf("%s of %s can also be %s", alias, commandPath(child), commandPath(other))
						}
					}
				}
			}
			words := append(slices.Clone(words), short)
			long := strings.Fields(commandPath(child))[1:]
			want := newSession(t).must(append(long, "--help")...).out
			if got := newSession(t).must(append(slices.Clone(words), "--help")...).out; got != want {
				t.Errorf("%q: got %s, want %s", words, got, want)
			}
			if got := newSession(t).must(append([]string{"help"}, words...)...).out; got != want {
				t.Errorf("help %q: got %s, want %s", words, got, want)
			}
			check(child, words)
		}
	}
	check(parser.Model.Node, nil)
	if found < 30 {
		t.Errorf("only %d aliases", found)
	}

	d := apitest.New(t)
	if long, short := on(t, d).must("device", "info"), on(t, d).must("d", "i"); short.out != long.out {
		t.Errorf("got %s, want %s", short.out, long.out)
	}
	newSession(t).fails(output.ExitUsage, "usage", "s")
}

// The help of the program has no verbs, so an error in one must not lead there.
func TestUsageErrorsPointToHelp(t *testing.T) {
	for hint, args := range map[string][]string{
		"lumicore --help":           {"nope"},
		"lumicore state --help":     {"state", "nope"},
		"lumicore state set --help": {"state", "set", "--nope"},
		"lumicore usb --help":       {"help", "usb", "nope"},
		"lumicore device --help":    {"d", "nope"},
	} {
		if r := newSession(t).run(args...); r.exit != output.ExitUsage || !strings.Contains(r.err, "See: "+hint+"\n") {
			t.Errorf("%q: got %s", args, r.err)
		}
	}
}

func TestStubsAreNotInHelp(t *testing.T) {
	_, stubs := commands(t)
	help := newSession(t).must("--help").out
	for _, stub := range stubs {
		name, _, _ := strings.Cut(stub, " [")
		if strings.Contains(help, "\n  "+name) {
			t.Errorf("%s is in the help:\n%s", name, help)
		}
		r := newSession(t).fails(output.ExitUsage, "not_built", append(strings.Fields(name), "x", "--flag", "-p", "a=1")...)
		if !strings.Contains(r.err, "lumicore "+name) {
			t.Errorf("%s: %s", name, r.err)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	d := apitest.New(t)
	for _, args := range [][]string{
		{"nope"}, {"state", "nope"}, {"--nope"}, {"state", "--nope"}, {"--host="}, {"state", "--host", ""}, {"--host", "a", "--profile", "b"}, {"state", "--host", "a", "--profile", "b"},
		{"help", "nope"}, {"help", "state", "nope"}, {"help", "state", "get", "x"}, {"help", "version", "x"}, {"state", "get", "x"}, {"state", "set"}, {"state", "set", "--transition-ms", "1"},
		{"state", "set", "--power", "maybe"}, {"state", "set", "--power="}, {"state", "set", "--brightness", "256"},
		{"state", "set", "--brightness", "101%"}, {"state", "set", "--fps", "x"}, {"state", "set", "--dither="}, {"state", "set", "--interrupt", ""},
		{"version", "--host", "a", "--profile", "b"}, {"state", "get", "--host="},
		{"state", "get", "--profile", ""}, {"state", "get", "--token-file="}, {"state", "get", "--host", "a", "--profile", "b"},
	} {
		on(t, d).fails(output.ExitUsage, "usage", args...)
	}
	if n := len(d.Requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

func TestTokenHasNoFlag(t *testing.T) {
	for _, args := range [][]string{{"--token", apitest.Token}, {"--token=" + apitest.Token}} {
		newSession(t).fails(output.ExitUsage, "usage", append([]string{"state", "get"}, args...)...) // checks for the token
	}
}

func TestExitCodes(t *testing.T) {
	newSession(t).fails(output.ExitUsage, "no_host", "state", "set", "--power", "off")

	d := apitest.New(t)
	answer := func(status int, code string) apitest.Fault {
		return apitest.Answer(status, nil, `{"error":{"code":"`+code+`","message":"m"}}`)
	}
	d.Next(answer(401, "unauthorized"), answer(400, "out_of_range"), answer(412, "config_changed"),
		apitest.Answer(302, http.Header{"Location": {"/"}}, ""), apitest.Answer(200, nil, "<html>"))
	on(t, d).fails(output.ExitToken, "unauthorized", "state", "get")
	on(t, d).fails(output.ExitRefused, "out_of_range", "state", "get")
	on(t, d).fails(output.ExitConflict, "config_changed", "state", "get")
	on(t, d).fails(output.ExitError, "redirect", "state", "get")
	on(t, d).fails(output.ExitError, "bad_answer", "state", "get")

	d.Stop()
	on(t, d).fails(output.ExitUnreachable, "unreachable", "state", "get")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, err bytes.Buffer
	if exit := Main(ctx, []string{"state", "get"}, on(t, apitest.New(t)).streams(&out, &err)); exit != output.ExitInterrupted {
		t.Errorf("interrupted: exit code %d", exit)
	}
}

func TestJSONFromEnv(t *testing.T) {
	s := on(t, apitest.New(t))
	for value, want := range map[string]bool{"1": true, "true": true, "0": false, "": false} {
		s.env["LUMICORE_JSON"] = value
		if got := json.Valid([]byte(s.must("state", "get").out)); got != want {
			t.Errorf("%q: JSON is %v", value, got)
		}
	}
	s.env["LUMICORE_JSON"] = "1"
	if json.Valid([]byte(s.must("state", "get", "--json=false").out)) {
		t.Error("the flag does not win")
	}
}

func TestDebug(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.env["LUMICORE_TOKEN"] = apitest.Token
	if r := s.must("state", "get", "--debug"); !strings.Contains(r.err, "debug: > GET http://"+d.Host()+"/api/v1/state") {
		t.Errorf("got %s", r.err)
	}
}

// app makes what a command would get, for parts that no command of its own shows yet.
func (s *session) app(globals Globals) (*App, *bytes.Buffer) {
	var out bytes.Buffer
	env := s.streams(&out, &out)
	return &App{Globals: &globals, Ctx: s.t.Context(), Out: output.New(env.Streams, false), env: env}, &out
}

func TestTokenGoesOnlyToItsDevice(t *testing.T) {
	desk, other := apitest.New(t), apitest.New(t)
	s := newSession(t)
	s.writeConfig(`default = "desk"
[profiles.desk]
host = "` + desk.Host() + `"
token = "` + apitest.Token + `"
id = "0102a3040abc"
`)

	for name, choose := range map[string]func(*Globals){
		"--host":        func(g *Globals) { g.Host = other.Host() },
		"LUMICORE_HOST": func(*Globals) { s.env["LUMICORE_HOST"] = other.Host() },
	} {
		var g Globals
		choose(&g)
		app, _ := s.app(g)
		if _, err := app.TokenClient(); !errors.Is(err, api.ErrNoToken) {
			t.Errorf("%s: got %v", name, err)
		}
		client, err := app.Client()
		if err != nil || client.Host() != other.Host() || client.HasToken() {
			t.Errorf("%s: has a token: %v", name, err)
		}
		delete(s.env, "LUMICORE_HOST")
	}

	app, _ := s.app(Globals{Debug: true})
	client, err := app.TokenClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CheckToken(t.Context()); err != nil {
		t.Error(err)
	}

	// Now another device has the address.
	desk.Update(func(d *apitest.Device) { d.Info.ID = "ffffffffffff" })
	before := len(desk.Requests())
	app, shown := s.app(Globals{Debug: true})
	if client, err = app.TokenClient(); err != nil {
		t.Fatal(err)
	}
	if e := explain(client.CheckToken(t.Context())); e.Code != "wrong_device" || e.Exit != output.ExitError {
		t.Errorf("got %+v", e)
	}
	for _, r := range append(desk.Requests()[before:], other.Requests()...) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("the token was sent with %s %s", r.Method, r.Path)
		}
	}
	if strings.Contains(shown.String(), apitest.Token) {
		t.Error("--debug shows the token")
	}
}

func TestTokenFile(t *testing.T) {
	s := on(t, apitest.New(t))
	path := filepath.Join(s.folder, "token")
	if err := os.WriteFile(path, []byte(apitest.Token+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.input = apitest.Token + "\n"
	for _, file := range []string{path, "-"} {
		app, _ := s.app(Globals{TokenFile: file})
		client, err := app.TokenClient()
		if err != nil {
			t.Fatal(err)
		}
		if err := client.CheckToken(t.Context()); err != nil {
			t.Errorf("%s: %v", file, err)
		}
	}
	s.input = apitest.Token + " x"
	s.fails(output.ExitToken, "invalid_token", "state", "get", "--token-file", "-")
	s.fails(output.ExitError, "error", "state", "get", "--token-file", path+"x")
}

func TestVersion(t *testing.T) {
	newSession(t).golden(nil, "version", "version")
	d := apitest.New(t)
	on(t, d).golden(d, "version_device", "version")
	newSession(t).fails(output.ExitUsage, "unknown_profile", "version", "--profile", "nope")
	d.Stop()
	r := on(t, d).must("version")
	if !strings.Contains(r.out, "lumicore 1.2.3") || !strings.Contains(r.err, "warning: no firmware version") {
		t.Errorf("got %+v", r)
	}
}
