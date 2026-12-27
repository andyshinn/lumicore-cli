package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

const (
	composed   = "Caf\u00e9"  // NFC
	decomposed = "Cafe\u0301" // NFD, looks the same
)

func withPresets(t *testing.T, names ...string) *apitest.Device {
	t.Helper()
	d := apitest.New(t)
	for i, name := range names {
		preset := apitest.Preset{Name: name, Segments: json.RawMessage(`[{"effect":"fire","params":{"cooling":30,"extra":1.50}}]`)}
		if i == 0 {
			ms := 700
			preset.TransitionMS = &ms
		}
		d.Presets = append(d.Presets, preset)
	}
	return d
}

func presetNames(d *apitest.Device) string {
	var names []string
	d.Update(func(d *apitest.Device) {
		for _, p := range d.Presets {
			names = append(names, p.Name)
		}
	})
	return strings.Join(names, "|")
}

// changes are the requests that are not a GET.
func changes(d *apitest.Device) string {
	var list []string
	for _, r := range d.Requests() {
		if r.Method != http.MethodGet {
			list = append(list, r.Method+" "+r.Path)
		}
	}
	return strings.Join(list, "|")
}

func TestPresetList(t *testing.T) {
	d := withPresets(t, "Movie night / 2", "Evening")
	d.Presets = append(d.Presets, apitest.Preset{Name: "Broken"})
	on(t, d).golden(d, "preset_list", "preset", "list")
	on(t, apitest.New(t)).golden(nil, "preset_list_empty", "preset", "list")
}

func TestPresetSaveAndApply(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.must("segment", "set", "0", "--effect", "comets", "-p", "count=5")
	s.golden(d, "preset_save", "preset", "save", "Movie night", "--transition-ms", "300", "--yes")
	s.must("segment", "set", "0", "--effect", "fire")
	s.golden(d, "preset_apply", "preset", "apply", "Movie night", "--transition-ms", "0")
	s.golden(d, "preset_apply_unknown", "preset", "apply", "Evening")
	requests := d.Requests()
	if got := string(requests[len(requests)-2].Body); got != "{}" {
		t.Errorf("sent %s", got)
	}
}

// The preset has the effect that is selected, not the script.
func TestPresetSaveWhileLive(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.must("segment", "set", "0", "-p", "cooling=30")
	d.Update(func(d *apitest.Device) { d.RunScript(d.Effects[2]) })
	s.must("preset", "save", "Evening")
	d.Update(func(d *apitest.Device) {
		if d.Segment.Script == nil {
			t.Error("saving has ended the live script")
		}
	})
	if got := s.must("preset", "apply", "Evening", "--json").out; !strings.Contains(got, `"cooling": 30`) {
		t.Errorf("got %s", got)
	}
}

func TestPresetSaveReplacesOnlyWhenAsked(t *testing.T) {
	d := withPresets(t, composed)
	s := on(t, d)
	s.fails(output.ExitUsage, "confirmation_needed", "preset", "save", decomposed)
	s.terminal, s.input = true, "\n"
	if r := s.run("preset", "save", composed); r.exit != output.ExitError || changes(d) != "" {
		t.Errorf("got %+v, sent %s", r, changes(d))
	}
	s.input = "y\n"
	s.must("preset", "save", composed)
	s.fails(output.ExitRefused, "invalid_name", "preset", "save", strings.Repeat("x", 33))
	s.fails(output.ExitRefused, "invalid_name", "preset", "save", "..")
}

func TestPresetNamesAreNFC(t *testing.T) {
	d := apitest.New(t)
	s := on(t, d)
	s.must("preset", "save", decomposed)
	if got := presetNames(d); got != composed {
		t.Errorf("saved %q", got)
	}
	s.must("preset", "apply", decomposed)
	s.must("preset", "rename", decomposed, decomposed+"2")
	if got := presetNames(d); got != composed+"2" {
		t.Errorf("renamed to %q", got)
	}
	s.must("preset", "delete", decomposed+"2", "--yes")
	if got := presetNames(d); got != "" {
		t.Errorf("still there: %q", got)
	}
}

// Another program has saved a name that is not NFC.
func TestPresetNamesOfOthers(t *testing.T) {
	d := withPresets(t, decomposed)
	s := on(t, d)
	s.must("preset", "apply", composed)
	s.must("preset", "rename", composed, composed) // a new name for the device, though it looks the same
	if got := presetNames(d); got != composed {
		t.Errorf("got %q", got)
	}

	d = withPresets(t, composed, decomposed)
	s = on(t, d)
	s.must("preset", "delete", decomposed, "--yes")
	if got := presetNames(d); got != composed {
		t.Errorf("the wrong one is gone, %q is left", got)
	}
}

func TestPresetRename(t *testing.T) {
	d := withPresets(t, "Evening", "Other")
	s := on(t, d)
	if got := s.must("preset", "rename", "Evening", "Late & long").out; got != "Renamed Evening to Late & long\n" {
		t.Errorf("got %q", got)
	}
	if got := changes(d); got != "PUT /presets/Late%20&%20long|DELETE /presets/Evening" {
		t.Errorf("sent %s", got)
	}
	d.Update(func(d *apitest.Device) {
		p := d.Presets[len(d.Presets)-1]
		if p.TransitionMS == nil || *p.TransitionMS != 700 || string(p.Segments) != `[{"effect":"fire","params":{"cooling":30,"extra":1.50}}]` {
			t.Errorf("the copy is %+v", p)
		}
	})
}

func TestPresetRenameLosesNothing(t *testing.T) {
	fault := func(d *apitest.Device, faults ...apitest.Fault) *apitest.Device {
		d.Next(faults...)
		return d
	}
	refuse := apitest.Answer(500, nil, `{"error":{"code":"save_failed","message":"could not write to flash"}}`)
	full := apitest.Answer(507, nil, `{"error":{"code":"storage_full","message":"there are 32 presets already, delete one"}}`)
	damaged := withPresets(t, "Old", "New")
	damaged.Presets[0].Segments = nil
	type renaming struct {
		device   *apitest.Device
		exit     int
		code     string
		old, new string
		left     string
	}
	const segments = `"segments":[{"effect":"fire","params":{"cooling":30,"extra":1.50}}]}`
	answers := func(body string) renaming {
		return renaming{fault(withPresets(t, "Old"), apitest.Pass, apitest.Answer(200, nil, body)), output.ExitError, "bad_answer", "Old", "New", "Old"}
	}
	for name, test := range map[string]renaming{
		"same name":         {withPresets(t, "Old"), output.ExitUsage, "usage", "Old", "Old", "Old"},
		"another one":       {withPresets(t, "Old", "New"), output.ExitUsage, "confirmation_needed", "Old", "New", "Old|New"},
		"unknown":           {withPresets(t, "New"), output.ExitRefused, "not_found", "Old", "New", "New"},
		"damaged":           {damaged, output.ExitRefused, "preset_damaged", "Old", "Newer", "Old|New"},
		"bad name":          {withPresets(t, "Old"), output.ExitRefused, "invalid_name", "Old", ".", "Old"},
		"cannot store":      {fault(withPresets(t, "Old"), apitest.Pass, refuse), output.ExitRefused, "save_failed", "Old", "New", "Old"},
		"no room":           {fault(withPresets(t, "Old"), apitest.Pass, full), output.ExitRefused, "storage_full", "Old", "New", "Old"},
		"connection breaks": {fault(withPresets(t, "Old"), apitest.Pass, apitest.Drop), output.ExitUnreachable, "unreachable", "Old", "New", "Old"},
		"answer breaks off": {fault(withPresets(t, "Old"), apitest.Pass, apitest.BreakOff), output.ExitUnreachable, "unreachable", "Old", "New", "Old"},
		"strange answer":    {fault(withPresets(t, "Old"), apitest.Pass, apitest.Answer(200, nil, "{}")), output.ExitError, "bad_answer", "Old", "New", "Old"},
		"no segments":       answers(`{"name":"New"}`),
		"stored damaged":    answers(`{"name":"New","transition_ms":null,"segments":null}`),
		"another name":      answers(`{"name":"Other","transition_ms":700,` + segments),
		"another time":      answers(`{"name":"New","transition_ms":null,` + segments),
		"another effect":    answers(`{"name":"New","transition_ms":700,"segments":[{"effect":"flow","params":{}}]}`),
		"another value":     answers(`{"name":"New","transition_ms":700,` + strings.Replace(segments, "30", "31", 1)),
		"nearly the value":  answers(`{"name":"New","transition_ms":700,` + strings.Replace(segments, "1.50", "1.50000000000000000001", 1)),
		"cannot delete":     {fault(withPresets(t, "Old"), apitest.Pass, apitest.Pass, refuse), output.ExitRefused, "save_failed", "Old", "New", "Old|New"},
	} {
		t.Run(name, func(t *testing.T) {
			on(t, test.device).fails(test.exit, test.code, "preset", "rename", test.old, test.new)
			if got := presetNames(test.device); got != test.left {
				t.Errorf("left: %s, want %s", got, test.left)
			}
		})
	}
}

// The device may write the same numbers in another way.
func TestPresetRenameWithOtherDigits(t *testing.T) {
	d := withPresets(t, "Old")
	d.Next(apitest.Pass, apitest.Answer(200, nil,
		`{"segments":[{"params":{"extra":15e-1,"cooling":30.0},"effect":"fire"}],"transition_ms":700,"name":"New"}`))
	on(t, d).must("preset", "rename", "Old", "New")
	if got := changes(d); !strings.HasSuffix(got, "|DELETE /presets/Old") {
		t.Errorf("sent %s", got)
	}
}

func TestPresetRenameReplaces(t *testing.T) {
	d := withPresets(t, "Old", "New")
	s := on(t, d)
	s.terminal, s.input = true, "y\n"
	if r := s.must("preset", "rename", "Old", "New"); !strings.Contains(r.err, "Replace the preset New? [y/N]") {
		t.Errorf("got %q", r.err)
	}
	if got := presetNames(d); got != "New" || d.Presets[0].TransitionMS == nil {
		t.Errorf("left: %s", got)
	}
}

func TestPresetDelete(t *testing.T) {
	d := withPresets(t, "a/b", "Other")
	s := on(t, d)
	s.fails(output.ExitUsage, "confirmation_needed", "preset", "delete", "a/b")
	if changes(d) != "" {
		t.Errorf("sent %s", changes(d))
	}
	s.golden(d, "preset_delete", "preset", "delete", "a/b", "--yes")
	if got := presetNames(d); got != "Other" {
		t.Errorf("left: %s", got)
	}
}
