// Package cli has the commands: one file per noun. The commands get everything through App.
package cli

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"

	"github.com/alecthomas/kong"

	"github.com/andyshinn/lumicore-cli/internal/output"
)

// Globals are the options that every command has.
type Globals struct {
	Host      string `help:"Address of the device ($$LUMICORE_HOST)." placeholder:"ADDRESS"`
	Profile   string `help:"Use the device of this profile ($$LUMICORE_PROFILE)." placeholder:"NAME"`
	TokenFile string `help:"Read the token of the device from this file, - for stdin (or $$LUMICORE_TOKEN)." placeholder:"PATH"`
	JSON      bool   `help:"Write JSON ($$LUMICORE_JSON=1)."` // see wantsJSON
	Yes       bool   `help:"Do not ask before deleting or replacing something."`
	Debug     bool   `help:"Show the requests on stderr, without the token."`
}

// The nouns. Each has its own file, where its verbs are added. Do not hide them here: hideStubs does
// that for those that are not built yet.
// An alias must not be the start of another name beside it, and once released it stays.
type grammar struct {
	Globals

	State      StateCmd      `cmd:"" aliases:"st" help:"Power, brightness, frame rate and transitions."`
	Segment    SegmentCmd    `cmd:"" aliases:"se" help:"The effect of a segment and its parameters."`
	Effect     EffectCmd     `cmd:"" aliases:"e" help:"Effects on the device, and developing them."`
	Palette    PaletteCmd    `cmd:"" aliases:"pa" help:"Color palettes."`
	Preset     PresetCmd     `cmd:"" aliases:"pre" help:"Saved looks."`
	Relay      RelayCmd      `cmd:"" aliases:"r" help:"Relays."`
	Config     ConfigCmd     `cmd:"" aliases:"conf" help:"The config of the device."`
	Device     DeviceCmd     `cmd:"" aliases:"d" help:"The device itself."`
	USB        USBCmd        `cmd:"" name:"usb" aliases:"u" help:"Flash and set up a device over USB."`
	Profile_   ProfileCmd    `cmd:"" name:"profile" aliases:"pro" help:"Devices that this program knows."` //nolint:revive,staticcheck // Globals has Profile
	Version    VersionCmd    `cmd:"" aliases:"v" help:"Version of this program, and of the device if one is chosen."`
	Completion CompletionCmd `cmd:"" help:"Completion for a shell."`
	Help       HelpCmd       `cmd:"" help:"Help for a command."`
}

// Main runs one command and returns the exit code.
func Main(ctx context.Context, args []string, env Env) int {
	out := output.New(env.Streams, wantsJSON(args, env.Getenv))
	err := run(ctx, args, env, out)
	if err == nil {
		return output.ExitOK
	}
	e := explain(err)
	out.Fail(e)
	return e.Exit
}

func run(ctx context.Context, args []string, env Env, out *output.Output) error {
	var g grammar
	helped := false
	parser, err := kong.New(&g,
		kong.Name("lumicore"),
		kong.Description("Control and set up Lumicore LED controllers."),
		kong.Writers(env.Streams.Out, env.Streams.Err),
		kong.ConfigureHelp(kong.HelpOptions{Compact: true, NoExpandSubcommands: true, WrapUpperBound: 100}),
		kong.Help(printHelp),
		kong.Exit(func(int) { helped = true }), // --help, the only one who calls it. Parsing goes on.
		kong.PostBuild(hideStubs),
	)
	if err != nil {
		return err
	}
	if len(args) > 1 && args[0] == completeCommand {
		return out.Shell(strings.Join(complete(parser.Model.Node, args[1:]), ""))
	}
	command, err := parser.Parse(args)
	if helped {
		return nil
	}
	bare := false // no verb: the help says which there are
	if err != nil {
		parsed, ok := needsCommand(err)
		if !ok {
			return usageError(err)
		}
		command, bare = parsed, true
	}
	for _, flag := range command.Flags() {
		// From a script with an empty variable. Going on would use another device than the one meant.
		value := reflect.Indirect(flag.Target) // some options are pointers
		if flag.Set && value.Kind() == reflect.String && value.String() == "" {
			return output.Usage("--%s is empty", flag.Name)
		}
	}
	if selected := command.Selected(); selected != nil {
		if err := checkBuilt(selected); err != nil {
			return err
		}
	}
	if bare {
		if g.Host != "" && g.Profile != "" { // commands find this when they look for the device
			return output.Usage("--host and --profile cannot be used together")
		}
		return command.PrintUsage(false)
	}
	return command.Run(newApp(ctx, out, &g.Globals, env))
}

// usageError points to the help of the command that was given, because that of the program has only the nouns.
func usageError(err error) error {
	e := output.Usage("%s", err)
	e.Hint = "See: lumicore --help"
	var parseError *kong.ParseError
	if errors.As(err, &parseError) && parseError.Context != nil {
		e.Hint = seeHelp(selectedNode(parseError.Context))
	}
	return e
}

// wantsJSON looks for --json before the arguments are parsed, because errors in them are JSON too.
func wantsJSON(args []string, getenv func(string) string) bool {
	on, err := strconv.ParseBool(getenv("LUMICORE_JSON"))
	asJSON := on && err == nil
	for _, arg := range args {
		name, value, hasValue := strings.Cut(arg, "=")
		if name == "--" {
			break
		}
		if name != "--json" {
			continue
		}
		on, err := strconv.ParseBool(value)
		asJSON = !hasValue || (on && err == nil)
	}
	return asJSON
}
