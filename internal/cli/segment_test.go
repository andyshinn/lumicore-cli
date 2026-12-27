package cli

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// patched is the body of the one PATCH that the device got, or empty.
func patched(t *testing.T, d *apitest.Device) string {
	t.Helper()
	body := ""
	for _, r := range d.Requests() {
		if r.Method == http.MethodGet {
			continue
		}
		if r.Method != http.MethodPatch || r.Path != "/segments/0" || body != "" {
			t.Errorf("sent %s %s %s", r.Method, r.Path, r.Body)
		}
		body = string(r.Body)
	}
	return body
}

func TestSegmentGet(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "segment_get", "segment", "get", "0")
	on(t, d).golden(d, "segment_get_unknown", "segment", "get", "1")

	d.Segment.Error = "fire:12: attempt to \x1b[31mcall a nil value"
	on(t, d).golden(d, "segment_get_error", "segment", "get", "0")

	d.Segment.Error = ""
	d.RunLive(d.Effects[2])
	on(t, d).golden(d, "segment_get_live", "segment", "get", "0")
}

func TestSegmentGetAfterLiveFailed(t *testing.T) {
	d := apitest.New(t)
	failed := apitest.Answer(200, nil, `{"effect":"fire","params":{},"error":null,"live":false,"hash":"00","live_error":"live:3: no"}`)
	d.Next(failed, failed)
	on(t, d).golden(d, "segment_get_live_failed", "segment", "get", "0")
}

func TestSegmentSet(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "segment_set", "segment", "set", "0", "--effect", "kinds",
		"-p", "speed=-1.50", "-p", "color=#00FF00", "-p", "center=-0.5,1", "--transition-ms", "0")
}

func TestSegmentSetSends(t *testing.T) {
	const reset = `{"params":{"cooling":55,"sparking":120,"palette":"heat","reverse":false}}`
	const kinds = `{"effect":"kinds","params":`
	for name, test := range map[string]struct{ args, want string }{
		"effect only":      {"--effect comets", `{"effect":"comets"}`},
		"time":             {"--effect comets --transition-ms 5", `{"effect":"comets","transition_ms":5}`},
		"current effect":   {"-p cooling=30 -p reverse=true", `{"params":{"cooling":30,"reverse":true}}`},
		"reset":            {"--reset", reset},
		"reset but one":    {"--reset -p cooling=30", strings.Replace(reset, "55", "30", 1)},
		"numbers":          {"--effect kinds -p speed=1e0 -p hold=30.0", kinds + `{"speed":1e0,"hold":30.0}}`},
		"whole numbers":    {"--effect kinds -p hold=300e-1 -p speed=1e-400", kinds + `{"hold":300e-1,"speed":1e-400}}`},
		"option as number": {"--effect kinds -p shape=2", kinds + `{"shape":"2"}}`},
		"earlier name":     {"--effect kinds -p pace=2", kinds + `{"speed":2}}`},
		"lists":            {"--effect kinds -p center=[0,1] -p ease=1,2,3,4", kinds + `{"center":[0,1],"ease":[1,2,3,4]}}`},
		"trigger":          {"--effect kinds -p flash=true", kinds + `{"flash":true}}`},
		"all defaults": {"--effect kinds --reset", kinds + `{"speed":0.5,"hold":100,"shape":"wave","color":"#ff8000",` +
			`"center":[0,0.5],"ease":[0,0,255,255]}}`},
	} {
		d := apitest.New(t)
		on(t, d).must(append([]string{"segment", "set", "0"}, strings.Fields(test.args)...)...)
		if got := patched(t, d); got != test.want {
			t.Errorf("%s: sent %s, want %s", name, got, test.want)
		}
	}
}

func TestSegmentSetWrongParams(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "segment_set_unknown_key", "segment", "set", "0", "-p", "colling=3")
	on(t, d).golden(d, "segment_set_wrong_type", "segment", "set", "0", "-p", "cooling=hot")
	const base = "color=#000000"
	for code, params := range map[string][]string{
		"usage":       {"cooling", "=3", ""},
		"unknown_key": {"count=3"},
		"invalid_type": {
			"speed=fast", "speed=", "speed=inf", "speed=0x10", "speed=null", "hold=1.5", "hold=30.0000000000000001", "hold=1e-400", "hold=-1e-99999999999999999999", "hold=305e-1", "hold=true",
			"center=1", "center=1,2,3", "center=1,x", "ease=1,2,3,4.5", "flash=false",
		},
	} {
		for _, param := range params {
			on(t, d).fails(output.ExitUsage, code, "segment", "set", "0", "--effect", "kinds", "-p", base, "-p", param)
		}
	}
	on(t, d).fails(output.ExitUsage, "duplicate_key", "segment", "set", "0", "--effect", "kinds", "-p", "speed=1", "-p", "pace=2")
	on(t, d).fails(output.ExitUsage, "usage", "segment", "set", "0", "-p", "cooling=1", "-p", "cooling=2")
	on(t, d).fails(output.ExitUsage, "usage", "segment", "set", "0", "--transition-ms", "5")
	on(t, d).fails(output.ExitRefused, "unknown_effect", "segment", "set", "0", "--effect", "nope", "-p", "cooling=1")
	on(t, d).fails(output.ExitRefused, "not_found", "segment", "set", "3", "-p", "cooling=1")
	if got := patched(t, d); got != "" {
		t.Errorf("sent %s", got)
	}
}

func TestSegmentSetRefusedByTheDevice(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.fails(output.ExitRefused, "out_of_range", "segment", "set", "0", "-p", "cooling=256")
	s.fails(output.ExitRefused, "unknown_palette", "segment", "set", "0", "-p", "palette=nope")
	s.fails(output.ExitRefused, "unknown_option", "segment", "set", "0", "--effect", "kinds", "-p", "shape=3")
	s.fails(output.ExitRefused, "unknown_effect", "segment", "set", "0", "--effect", "nope")
	s.fails(output.ExitRefused, "not_found", "segment", "set", "1", "--effect", "fire")
}

func TestSegmentSetWhileLive(t *testing.T) {
	d := apitest.New(t)
	d.Segment.Params[0].JSON = "30"
	d.RunLive(d.Effects[2])
	s := on(t, d)
	s.must("segment", "set", "0", "-p", "speed=2", "-p", "shape=2", "-p", "color=#00ff00", "-p", "center=0,1", "-p", "flash=true")
	want := `{"params":{"speed":2,"shape":"2","color":"#00ff00","center":[0,1],"flash":true}}`
	if got := patched(t, d); got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
	s.fails(output.ExitRefused, "unknown_key", "segment", "set", "0", "-p", "cooling=1")
	s.fails(output.ExitRefused, "invalid_type", "segment", "set", "0", "-p", "speed=fast")
	s.fails(output.ExitError, "no_schema", "segment", "set", "0", "--reset")
	if got := s.must("segment", "set", "0", "--effect", "fire").out; !strings.Contains(got, "cooling    30") {
		t.Errorf("the values before the live script are gone: %s", got)
	}
	d.Update(func(d *apitest.Device) {
		if d.Live != nil {
			t.Error("the live script still runs")
		}
	})
}

// What is selected stays behind a script of effect dev, also when that fails.
func TestSelectedEffectBehindEffectDev(t *testing.T) {
	dev := newDev(t, false, failingScript)
	dev.d.Update(func(d *apitest.Device) { d.Segment.Params[0].JSON = "30" })
	dev.pass(5 * time.Second)
	s := on(t, dev.d)
	if got := s.must("segment", "get", "0").out; !strings.Contains(got, "cooling    30") || !strings.Contains(got, "live:5: ") {
		t.Errorf("got %s", got)
	}
	if got := s.must("segment", "set", "0", "-p", "sparking=99").out; !strings.Contains(got, "cooling    30") || !strings.Contains(got, "live:5: ") {
		t.Errorf("got %s", got)
	}
}

func TestDeleteTheSelectedEffect(t *testing.T) {
	d := apitest.New(t)
	s := withToken(t, d)
	writeFile(t, "x.lua", goodScript)
	s.must("effect", "push", "x.lua")
	s.must("segment", "set", "0", "--effect", "x")
	s.must("effect", "delete", "x", "--yes")
	if got := s.must("segment", "get", "0").out; !strings.Contains(got, "fire") || !strings.Contains(got, "cooling    55") {
		t.Errorf("got %s", got)
	}
}
