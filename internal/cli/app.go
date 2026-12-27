package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/discover"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
	"github.com/andyshinn/lumicore-cli/internal/release"
)

// Env is what the program gets from the system. Tests make their own.
type Env struct {
	Streams output.Streams
	Getenv  func(string) string
	Version string
	Commit  string // empty if unknown, like Date
	Date    string
	USB     USB

	// For tests. nil: the real ones.
	Clock    *Clock
	Releases *release.Source
	Edit     func(env Env, path string) error
	OS       string // as runtime.GOOS
	// Browse is discover.Browse.
	Browse func(ctx context.Context, window time.Duration, log discover.Log) ([]discover.Device, error)
}

// App is what each command's Run gets.
type App struct {
	*Globals
	// Ctx ends on Ctrl-C.
	Ctx context.Context //nolint:containedctx // it lives as long as the command
	Out *output.Output

	env      Env
	clock    Clock
	profiles *profile.File
}

func newApp(ctx context.Context, out *output.Output, globals *Globals, env Env) *App {
	app := &App{Ctx: ctx, Out: out, Globals: globals, env: env, clock: realClock()}
	if env.Clock != nil {
		app.clock = *env.Clock
	}
	if env.Edit == nil {
		app.env.Edit = runEditor
	}
	return app
}

// Client returns a client for the device that the user chose, with its token if there is one.
func (a *App) Client() (*api.Client, error) {
	target, err := a.target()
	if err != nil {
		return nil, err
	}
	return a.connect(target), nil
}

// TokenClient is Client for commands that need the token. Without one it fails before anything is
// sent, so call it first. All requests of the command with the token go to the device that answers first.
func (a *App) TokenClient() (*api.Client, error) {
	client, err := a.Client()
	if err != nil {
		return nil, err
	}
	if !client.HasToken() {
		return nil, api.ErrNoToken
	}
	client.KeepDevice()
	return client, nil
}

// Confirm asks before something is deleted or replaced, unless --yes was given.
func (a *App) Confirm(format string, args ...any) error {
	return a.Out.Confirm(a.Ctx, a.Yes, format, args...)
}

func (a *App) connect(target profile.Target) *api.Client {
	options := api.Options{
		Token:     target.Token,
		ExpectID:  target.ID,
		UserAgent: "lumicore-cli/" + a.env.Version,
		Wait:      a.clock.Wait,
	}
	if a.Debug {
		options.Log = a.Out.Debug
	}
	return api.New(target.Host, options)
}

func (a *App) target() (profile.Target, error) {
	token, err := a.fileToken()
	if err != nil {
		return profile.Target{}, err
	}
	choice := profile.Choice{
		HostFlag:    a.Host,
		ProfileFlag: a.Profile,
		HostEnv:     a.env.Getenv("LUMICORE_HOST"),
		ProfileEnv:  a.env.Getenv("LUMICORE_PROFILE"),
		TokenFile:   token,
		TokenEnv:    a.env.Getenv("LUMICORE_TOKEN"),
	}
	known := &profile.File{} // a damaged file must not stop a command that does not need it
	if choice.NeedsProfile() {
		if known, err = a.Profiles(); err != nil {
			return profile.Target{}, err
		}
	}
	return known.Choose(choice)
}

// Profiles reads the config file of the CLI, once.
func (a *App) Profiles() (*profile.File, error) {
	if a.profiles != nil {
		return a.profiles, nil
	}
	path, err := profile.Path(a.env.Getenv)
	if err != nil {
		return nil, err
	}
	known, err := profile.Load(path)
	if err != nil {
		return nil, err
	}
	if known.Exposed {
		a.Out.Warn("other users of this computer can read %s, and the tokens in it. Fix it with: chmod 600 %s", path, path)
	}
	a.profiles = known
	return known, nil
}

// ChangeProfiles changes the config file of the CLI. change gets it as it is now, which can be different
// from what Profiles returned: another process may have written it in between.
func (a *App) ChangeProfiles(change func(*profile.File) error) (*profile.File, error) {
	seen, err := a.Profiles()
	if err != nil {
		return nil, err
	}
	known, err := profile.Change(a.Ctx, seen.Path(), change)
	if err != nil {
		return nil, err
	}
	a.profiles = known
	return known, nil
}

// fileToken reads --token-file. The errors do not contain what is in the file.
func (a *App) fileToken() (api.Token, error) {
	if a.TokenFile == "" {
		return "", nil
	}
	in := a.env.Streams.In
	if a.TokenFile != "-" {
		file, err := os.Open(a.TokenFile)
		if err != nil {
			return "", err
		}
		defer func() { _ = file.Close() }()
		in = file
	}
	text, err := io.ReadAll(io.LimitReader(in, 4096))
	if err != nil {
		return "", fmt.Errorf("cannot read the token: %w", err)
	}
	token, err := api.ParseToken(strings.TrimSpace(string(text)))
	if err != nil {
		return "", &output.Error{Exit: output.ExitToken, Code: "invalid_token", Message: "--token-file: " + err.Error()}
	}
	return token, nil
}
