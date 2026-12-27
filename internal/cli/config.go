package cli

import (
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

const maxConfigFile = 64 << 10 // the device takes 4 KB

// ConfigCmd is the noun "config". It is the config of the device: the CLI's own settings are only profiles.
type ConfigCmd struct {
	Get   ConfigGetCmd   `cmd:"" aliases:"g" help:"Show the config or one field of it."`
	Set   ConfigSetCmd   `cmd:"" aliases:"s" help:"Change fields of the config."`
	Edit  ConfigEditCmd  `cmd:"" aliases:"e" help:"Change the config in an editor."`
	Apply ConfigApplyCmd `cmd:"" aliases:"a" help:"Replace the config by a file."`
}

// deviceConfig is a config that was read, to change it and save it. The ETag makes sure that nobody else
// changed it in between.
type deviceConfig struct {
	*document            // all fields. Change it with set
	known     api.Config // those that have a name in Go, as they were read
}

func readConfig(app *App, client *api.Client) (*deviceConfig, error) {
	config, err := client.Config(app.Ctx)
	if err != nil {
		return nil, err
	}
	fields, err := parseDocument(config.Raw)
	if err != nil {
		return nil, err
	}
	return &deviceConfig{fields, config.Value}, nil
}

// save sends all fields. The device checks them and saves all or nothing. After an error that names a key,
// change it and save again.
func (c *deviceConfig) save(app *App, client *api.Client) (api.Result[api.SavedConfig], error) {
	return client.PutConfig(app.Ctx, c.bytes(), c.known.ETag)
}

// ConfigGetCmd is "config get".
type ConfigGetCmd struct {
	Key string `arg:"" optional:"" help:"A field, such as led_count."`
}

// Run shows the config. It has whatever fields the device has.
func (c *ConfigGetCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	config, err := readConfig(app, client)
	if err != nil {
		return err
	}
	if c.Key == "" {
		return app.Out.Result(jsontext.Value(config.bytes()), func(t *output.Text) { printLeaves(t, config.leaves()) })
	}
	value, found := config.values[c.Key]
	if !found {
		return unknownField(c.Key, config.document)
	}
	return app.Out.Result(value, func(t *output.Text) {
		if leaves := leavesOf(c.Key, value); len(leaves) != 1 || leaves[0].key != c.Key {
			printLeaves(t, leaves)
			return
		}
		t.Line("%s", plainValue(value))
	})
}

func printLeaves(t *output.Text, leaves []leaf) {
	for _, l := range leaves {
		t.Field(l.key, "%s", plainValue(l.value))
	}
}

func unknownField(key string, config *document) error {
	return output.Usage("the config has no field %s. It has: %s", key, strings.Join(config.names, ", "))
}

// ConfigSetCmd is "config set".
type ConfigSetCmd struct {
	Values  []string `arg:"" name:"key=value" help:"Fields and their new values, such as led_count=60."`
	Restart bool     `help:"Restart the device if the change needs that, and wait for it."`
}

// Run changes fields in one step.
func (c *ConfigSetCmd) Run(app *App) error {
	values := map[string]string{}
	var keys []string
	for _, pair := range c.Values {
		key, value, found := strings.Cut(pair, "=")
		if !found || key == "" {
			return output.Usage("%q is not of the form key=value", pair)
		}
		if _, twice := values[key]; twice {
			return output.Usage("%s is given twice", key)
		}
		keys = append(keys, key)
		values[key] = value
	}
	client, err := app.TokenClient()
	if err != nil {
		return err
	}
	config, err := readConfig(app, client)
	if err != nil {
		return err
	}
	for _, key := range keys {
		old, found := config.values[key]
		if !found {
			return unknownField(key, config.document)
		}
		value, err := likeOld(key, values[key], old)
		if err != nil {
			return err
		}
		if err := config.set(key, value); err != nil {
			return err
		}
	}
	saved, err := config.save(app, client)
	if err != nil {
		return err
	}
	return finishConfig(app, client, saved, c.Restart)
}

// likeOld gives a value the type of the current one. The device checks the rest.
func likeOld(key, text string, old jsontext.Value) (any, error) {
	switch kind := old.Kind(); kind {
	case '"':
		return text, nil
	case 't', 'f':
		if text != "true" && text != "false" {
			return nil, output.Usage("%s must be true or false", key)
		}
		return text == "true", nil
	case '0':
		number := jsontext.Value(text)
		if !number.IsValid() || number.Kind() != '0' {
			return nil, output.Usage("%s must be a number", key)
		}
		return number, nil
	}
	return nil, output.Usage("%s is not a single value. Change it with: lumicore config edit", key)
}

// ConfigApplyCmd is "config apply".
type ConfigApplyCmd struct {
	File    string `arg:"" help:"A whole config, as from: lumicore config get --json. - for stdin."`
	DryRun  bool   `help:"Only show the differences."`
	Restart bool   `help:"Restart the device if the change needs that, and wait for it."`
}

// Help is shown with --help.
func (*ConfigApplyCmd) Help() string {
	return "It shows the differences to the config of the device before it sends the file. The device checks the " +
		"values only then, so --dry-run does not find a wrong one."
}

// Run replaces the config.
func (c *ConfigApplyCmd) Run(app *App) error {
	if c.DryRun && c.Restart {
		return output.Usage("--dry-run and --restart cannot be used together")
	}
	if c.File == "-" && app.TokenFile == "-" {
		return output.Usage("only one of the config and the token can come from stdin")
	}
	file, err := c.read(app)
	if err != nil {
		return err
	}
	connect := app.TokenClient
	if c.DryRun {
		connect = app.Client
	}
	client, err := connect()
	if err != nil {
		return err
	}
	config, err := readConfig(app, client)
	if err != nil {
		return err
	}
	changes := differences(config.document, file)
	if c.DryRun {
		return app.Out.Result(map[string]any{"changes": changes}, func(t *output.Text) {
			if len(changes) == 0 {
				t.Line("No differences")
			}
			for _, change := range changes {
				t.Line("%s", change)
			}
		})
	}
	if len(changes) == 0 {
		app.Out.Note("No differences")
	}
	for _, change := range changes {
		app.Out.Note("%s", change)
	}
	config.document = file
	saved, err := config.save(app, client)
	if err != nil {
		return err
	}
	return finishConfig(app, client, saved, c.Restart)
}

func (c *ConfigApplyCmd) read(app *App) (*document, error) {
	in, name := app.env.Streams.In, "stdin"
	if c.File != "-" {
		file, err := os.Open(c.File)
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		in, name = file, c.File
	}
	text, err := io.ReadAll(io.LimitReader(in, maxConfigFile+1))
	if err != nil {
		return nil, err
	}
	if len(text) > maxConfigFile {
		err = errors.New("it is too long for a config")
	}
	var config *document
	if err == nil {
		config, err = parseDocument(withoutComments(text))
	}
	if err != nil {
		return nil, invalidConfig(name + ": " + err.Error())
	}
	return config, nil
}

func invalidConfig(message string) *output.Error {
	return &output.Error{Exit: output.ExitUsage, Code: "invalid_config", Message: message}
}

// finishConfig restarts the device if that is wanted and needed, and prints the result.
func finishConfig(app *App, client *api.Client, saved api.Result[api.SavedConfig], wanted bool) error {
	answer, err := parseDocument(saved.Raw)
	if err != nil {
		return err
	}
	needed := saved.Value.RestartRequired
	if needed && wanted {
		if _, err := restart(app, client); err != nil {
			e := *explain(err)
			e.Message = "the config was saved, but the restart failed: " + e.Message
			return &e
		}
		// What the device would say now.
		if err := answer.set("restart_required", false); err != nil {
			return err
		}
	}
	return app.Out.Result(jsontext.Value(answer.bytes()), func(t *output.Text) {
		switch {
		case needed && wanted:
			t.Line("Saved. The device has restarted and uses the config")
		case needed:
			t.Line("Saved. The device uses it after a restart: lumicore device restart")
		default:
			t.Line("Saved. The device uses it already")
		}
	})
}
