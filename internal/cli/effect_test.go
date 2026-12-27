package cli

import (
	"testing"

	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

func TestEffectList(t *testing.T) {
	d := apitest.New(t)
	d.Effects = append(d.Effects, apitest.Effect{Slug: "broken", Damaged: true})
	on(t, d).golden(d, "effect_list", "effect", "list")
}

func TestEffectShow(t *testing.T) {
	d := apitest.New(t)
	saved := 2000
	d.Effects[2].SavedTransitionMS = &saved
	on(t, d).golden(d, "effect_show", "effect", "show", "kinds")
	on(t, d).golden(d, "effect_show_unknown", "effect", "show", "nope")

	d.Effects[1].Params = nil
	on(t, d).golden(d, "effect_show_no_params", "effect", "show", "comets")
}

func TestEffectTiming(t *testing.T) {
	d := apitest.New(t)
	on(t, d).golden(d, "effect_timing", "effect", "timing", "fire", "1500")
	on(t, d).golden(d, "effect_timing_default", "effect", "timing", "fire", "default")
	for i, want := range []string{`{"transition_ms":1500}`, `{"transition_ms":1500}`, `{"transition_ms":null}`} {
		if got := string(d.Requests()[i].Body); got != want {
			t.Errorf("sent %s, want %s", got, want)
		}
	}
	on(t, d).fails(output.ExitUsage, "usage", "effect", "timing", "fire", "soon")
	on(t, d).fails(output.ExitRefused, "out_of_range", "effect", "timing", "fire", "60001")
	on(t, d).fails(output.ExitRefused, "not_found", "effect", "timing", "nope", "1")
}

func TestMissingEndpoint(t *testing.T) {
	d := apitest.New(t)
	old := apitest.Answer(404, nil, `{"error":{"code":"not_found","message":"no such resource"}}`)
	d.Next(old, old)
	on(t, d).golden(d, "missing_endpoint", "preset", "apply", "x")
}
