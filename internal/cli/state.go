package cli

import (
	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// StateCmd is the noun "state".
type StateCmd struct {
	Get StateGetCmd `cmd:"" aliases:"g" help:"Show power, brightness, frame rate and transitions."`
	Set StateSetCmd `cmd:"" aliases:"s" help:"Change what is given, in one step."`
}

// StateGetCmd is "state get".
type StateGetCmd struct{}

// Run shows the state.
func (*StateGetCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	state, err := client.State(app.Ctx)
	if err != nil {
		return err
	}
	return printState(app, state)
}

// StateSetCmd is "state set". The device checks the ranges, except those of our own types.
type StateSetCmd struct {
	Power      *OnOff      `help:"on or off." placeholder:"on|off" values:"on,off"`
	Brightness *Brightness `help:"0 to 255, or 0% to 100%." placeholder:"N|N%"`
	FPS        *int        `help:"Target frame rate." placeholder:"N"`
	SwitchMS   *int        `name:"switch-ms" help:"Transition time when the effect changes." placeholder:"MS"`
	ValueMS    *int        `name:"value-ms" help:"Transition time when a value changes." placeholder:"MS"`
	Interrupt  *string     `help:"What a new change does to a running transition: blend, finish or cut." placeholder:"MODE" values:"blend,finish,cut"`
	Dither     *string     `help:"When to dither: fades, always, off or fixed." placeholder:"MODE" values:"fades,always,off,fixed"`

	TransitionMS *int `name:"transition-ms" help:"Transition time for this change only." placeholder:"MS"`
}

// Run changes the state.
func (c *StateSetCmd) Run(app *App) error {
	patch := api.StatePatch{
		On:         (*bool)(c.Power),
		Brightness: (*int)(c.Brightness),
		TargetFPS:  c.FPS,
	}
	transitions := api.TransitionsPatch{
		SwitchMS: c.SwitchMS, ValueMS: c.ValueMS, Interrupt: c.Interrupt, Dither: c.Dither,
	}
	if transitions != (api.TransitionsPatch{}) {
		patch.Transitions = &transitions
	}
	if patch == (api.StatePatch{}) {
		return output.Usage("nothing to change: give at least one of --power, --brightness, --fps, " +
			"--switch-ms, --value-ms, --interrupt and --dither")
	}
	patch.TransitionMS = c.TransitionMS

	client, err := app.Client()
	if err != nil {
		return err
	}
	state, err := client.PatchState(app.Ctx, patch)
	if err != nil {
		return err
	}
	return printState(app, state)
}

func printState(app *App, state api.Result[api.State]) error {
	return app.Out.Result(state.Raw, func(t *output.Text) {
		s := state.Value
		t.Field("Power", "%s", onOff(s.On))
		t.Field("Brightness", "%d (%d%%)", s.Brightness, (s.Brightness*100+127)/255)
		t.Field("Target FPS", "%d", s.TargetFPS)
		t.Field("Switch time", "%d ms", s.Transitions.SwitchMS)
		t.Field("Value time", "%d ms", s.Transitions.ValueMS)
		t.Field("Interrupt", "%s", s.Transitions.Interrupt)
		t.Field("Dither", "%s", s.Transitions.Dither)
	})
}
