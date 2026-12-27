package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// EffectCmd is the noun "effect". Its verbs are in effect.go, effect_files.go and effect_dev.go.
type EffectCmd struct {
	List   EffectListCmd   `cmd:"" aliases:"ls" help:"List the effects."`
	Show   EffectShowCmd   `cmd:"" aliases:"s" help:"Show the parameters of an effect."`
	Timing EffectTimingCmd `cmd:"" aliases:"t" help:"Set the transition time of an effect."`

	Push   EffectPushCmd   `cmd:"" help:"Store a script on the device."`
	Pull   EffectPullCmd   `cmd:"" help:"Download a script."`
	Delete EffectDeleteCmd `cmd:"" aliases:"del" help:"Delete a script from the device."`

	Dev EffectDevCmd `cmd:"" help:"Run a script on each save, without storing it."`
}

// EffectListCmd is "effect list".
type EffectListCmd struct{}

// Run lists the effects.
func (*EffectListCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	list, err := client.Effects(app.Ctx)
	if err != nil {
		return err
	}
	return app.Out.Result(list.Raw, func(t *output.Text) {
		t.Table("Effect", "Name", "Version", "Origin")
		for _, effect := range list.Value.Effects {
			version := "damaged"
			if effect.Version != nil {
				version = strconv.Itoa(*effect.Version)
			}
			t.Row(effect.Slug, effect.Name, version, origin(effect.Builtin))
		}
	})
}

func origin(builtin bool) string {
	if builtin {
		return "built in"
	}
	return "user"
}

const effectHint = "See: lumicore effect list"

// EffectShowCmd is "effect show".
type EffectShowCmd struct {
	Slug string `arg:"" help:"Name of the effect, as in the list."`
}

// Run shows an effect and its parameters.
func (c *EffectShowCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	effect, err := client.Effect(app.Ctx, c.Slug)
	if err != nil {
		return notFound(err, effectHint, "there is no effect %s", c.Slug)
	}
	return app.Out.Result(effect.Raw, func(t *output.Text) {
		e := effect.Value
		t.Field("Effect", "%s, %s", e.Slug, origin(e.Builtin))
		t.Field("Name", "%s", e.Name)
		t.Field("Version", "%d", e.Version)
		if e.Attribution != "" {
			t.Field("By", "%s", e.Attribution)
		}
		if e.TransitionMS != nil {
			t.Field("Transition", "%d ms", *e.TransitionMS)
		}
		if e.SavedTransitionMS != nil {
			t.Field("Your transition", "%d ms", *e.SavedTransitionMS)
		}
		if len(e.Schema.Properties) == 0 {
			return
		}
		t.Line("")
		t.Table("Parameter", "Type", "Values", "Default", "Description")
		for _, param := range e.Schema.Properties {
			t.Row(param.Key, cmp.Or(param.Extra.Type, param.Type), allowed(param), showValue(param.Default), describeParam(param))
		}
	})
}

// allowed says in a few words which values a parameter can have.
func allowed(p api.ParamSchema) string {
	limits := p
	if p.Items != nil {
		limits = *p.Items
	}
	text := strings.Join(p.Enum, ", ")
	switch {
	case p.Const != nil:
		text = showValue(p.Const)
	case limits.Minimum != nil && limits.Maximum != nil:
		text = showValue(limits.Minimum) + " to " + showValue(limits.Maximum)
		if p.Extra.Unit != "" {
			text += " " + p.Extra.Unit
		}
	}
	return text
}

func describeParam(p api.ParamSchema) string {
	text := p.Title
	for _, sentinel := range p.Extra.Sentinels {
		text += ", " + showValue(sentinel.Value) + ": " + sentinel.Label
	}
	if dep := p.Extra.Dep; dep != nil {
		if dep.Is != nil {
			text += ", if " + dep.Key + " is " + showValue(dep.Is)
		} else {
			text += ", if " + dep.Key + " is not " + showValue(dep.IsNot)
		}
	}
	return text
}

// showValue writes the value of a parameter as "segment set -p" reads it.
func showValue(value json.RawMessage) string {
	var text string
	if json.Unmarshal(value, &text) == nil {
		return text
	}
	var list []json.RawMessage
	if json.Unmarshal(value, &list) == nil && list != nil {
		parts := make([]string, len(list))
		for i, part := range list {
			parts[i] = showValue(part)
		}
		return strings.Join(parts, ",")
	}
	return string(value)
}

// EffectTimingCmd is "effect timing".
type EffectTimingCmd struct {
	Slug string `arg:"" help:"Name of the effect."`
	Time Timing `arg:"" help:"Milliseconds, or default to use the time of the effect or the device again." values:"default"`
}

// Timing is a time in milliseconds, or nil for "default".
type Timing struct{ MS *int }

// UnmarshalText reads the value.
func (v *Timing) UnmarshalText(text []byte) error {
	if string(text) == "default" {
		v.MS = nil
		return nil
	}
	ms, err := strconv.Atoi(string(text))
	if err != nil {
		return errors.New("must be a number of milliseconds, or default")
	}
	v.MS = &ms
	return nil
}

// Run saves the time.
func (c *EffectTimingCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	timing, err := client.SetEffectTiming(app.Ctx, c.Slug, c.Time.MS)
	if err != nil {
		return notFound(err, effectHint, "there is no effect %s", c.Slug)
	}
	return app.Out.Result(timing.Raw, func(t *output.Text) {
		if ms := timing.Value.SavedTransitionMS; ms != nil {
			t.Line("%s changes in %d ms", timing.Value.Slug, *ms)
		} else {
			t.Line("%s has no time of its own any more", timing.Value.Slug)
		}
	})
}
