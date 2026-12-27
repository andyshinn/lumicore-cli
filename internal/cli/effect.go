package cli

// EffectCmd is the noun "effect". Its verbs are in effect.go, effect_files.go and effect_dev.go.
type EffectCmd struct {
	List   EffectListCmd   `cmd:"" help:"List the effects."`
	Show   EffectShowCmd   `cmd:"" help:"Show the parameters of an effect."`
	Timing EffectTimingCmd `cmd:"" help:"Set the transition time of an effect."`

	Push   EffectPushCmd   `cmd:"" help:"Store a script on the device."`
	Pull   EffectPullCmd   `cmd:"" help:"Download a script."`
	Delete EffectDeleteCmd `cmd:"" help:"Delete a script from the device."`

	Dev EffectDevCmd `cmd:"" help:"Run a script on each save, without storing it."`
}

// EffectListCmd is "effect list".
type EffectListCmd struct {
	Stub
}

// EffectShowCmd is "effect show".
type EffectShowCmd struct {
	Stub
}

// EffectTimingCmd is "effect timing".
type EffectTimingCmd struct {
	Stub
}
