package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

func TestPaletteListAndShow(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "palette_list", "palette", "list")
	on(t, d).golden(d, "palette_show", "palette", "show", "dusk")
	on(t, d).golden(d, "palette_show_unknown", "palette", "show", "nope")
}

func TestPalettePullToStdout(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "palette_pull", "palette", "pull", "dusk")
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// What pull writes, push takes, also with a name that is hard for a terminal or JSON.
func TestPalettePullAndPush(t *testing.T) {
	d := apitest.New(t)
	d.Palettes[2].Name = "\x01\u009b\u202e<ä>\"\\\n"
	s := on(t, d)
	file := filepath.Join(t.TempDir(), "copy.json")
	s.must("palette", "pull", "dusk", "-o", file)
	s.must("palette", "push", file)
	s.input = s.must("palette", "pull", "dusk").out
	if s.input != readFile(t, file) {
		t.Errorf("stdout has %q, the file %q", s.input, readFile(t, file))
	}
	s.must("palette", "push", "-", "--slug", "second")
	d.Update(func(d *apitest.Device) {
		for _, p := range d.Palettes[3:] {
			if p.Name != d.Palettes[2].Name || !reflect.DeepEqual(p.Stops, d.Palettes[2].Stops) {
				t.Errorf("got %+v, want %+v", p, d.Palettes[2])
			}
		}
		if len(d.Palettes) != 5 || d.Palettes[3].Slug != "copy" || d.Palettes[4].Slug != "second" {
			t.Errorf("got %+v", d.Palettes)
		}
	})
}

func TestPalettePullKeepsOtherFiles(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	file := filepath.Join(t.TempDir(), "heat.json")
	writeFile(t, file, "mine")
	s.fails(output.ExitUsage, "confirmation_needed", "palette", "pull", "heat", "-o", file)
	if got := readFile(t, file); got != "mine" {
		t.Errorf("the file has %q", got)
	}
	s.must("palette", "pull", "heat", "-o", file, "--yes")
	s.must("palette", "pull", "heat", "-o", file) // it has this already
	s.fails(output.ExitRefused, "not_found", "palette", "pull", "nope", "-o", file)
}

func TestPalettePush(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	folder := t.TempDir()
	file := filepath.Join(folder, "dawn.json")
	// More than 2048 bytes, which the device would refuse.
	writeFile(t, file, "\ufeff"+`{"name": "Dawn", "stops": [`+strings.Repeat("\r\n", 2000)+`{"at": 0, "color": "#000000"}, {"at": 255, "color": "#FF8000"}]}`)
	if got := s.must("palette", "push", file).out; got != "Stored dawn: Dawn\n" {
		t.Errorf("got %q", got)
	}
	s.fails(output.ExitRefused, "builtin", "palette", "push", file, "--slug", "heat")
	s.fails(output.ExitRefused, "invalid_slug", "palette", "push", file, "--slug", "No good")

	writeFile(t, file, `{"name":"x","stops":[{"at":0,"color":"#000000"},{"at":300,"color":"#000000"}]}`)
	if r := s.fails(output.ExitRefused, "out_of_range", "palette", "push", file); !strings.Contains(r.err, `"key":"stops[1].at"`) {
		t.Errorf("got %s", r.err)
	}
	for text, line := range map[string]string{
		"{\n\"name\": x\n}": `"line":2}`,
		"{\"name\": \"x\"," + strings.Repeat("\n", 9) + "x}": `"line":10}`,
		"{\n\"name\": \"x\n\"}":                              `"line":2}`,
	} {
		writeFile(t, file, text)
		if r := s.fails(output.ExitError, "invalid_json", "palette", "push", file); !strings.Contains(r.err, line) {
			t.Errorf("%q: got %s, want %s", text, r.err, line)
		}
	}
	s.fails(output.ExitUsage, "usage", "palette", "push", "-")
	s.fails(output.ExitError, "error", "palette", "push", filepath.Join(folder, "missing.json"))
}

func TestPaletteDelete(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.fails(output.ExitUsage, "confirmation_needed", "palette", "delete", "dusk")
	if len(d.Requests()) > 0 {
		t.Error("something was sent without an answer to the question")
	}
	s.terminal, s.input = true, "n\n"
	if r := s.run("palette", "delete", "dusk"); r.exit != output.ExitError || len(d.Requests()) > 0 {
		t.Errorf("got %+v", r)
	}
	s.fails(output.ExitRefused, "builtin", "palette", "delete", "heat", "--yes")
	s.fails(output.ExitRefused, "not_found", "palette", "delete", "nope", "--yes")
	if got := s.must("palette", "delete", "dusk", "--yes", "--json").out; got != "{\n  \"deleted\": \"dusk\"\n}\n" {
		t.Errorf("got %s", got)
	}
}
