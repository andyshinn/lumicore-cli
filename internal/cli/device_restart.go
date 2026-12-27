package cli

import "github.com/andyshinn/lumicore-cli/internal/output"

// DeviceRestartCmd is "device restart".
type DeviceRestartCmd struct{}

// Help is shown with --help.
func (*DeviceRestartCmd) Help() string {
	return "It ends when the device answers again. Pending changes are saved before."
}

// Run restarts the device and waits for it.
func (*DeviceRestartCmd) Run(app *App) error {
	client, err := app.TokenClient()
	if err != nil {
		return err
	}
	info, err := restart(app, client)
	if err != nil {
		return err
	}
	return app.Out.Result(map[string]any{"restarted": true, "id": info.ID}, func(t *output.Text) {
		t.Line("Restarted: %s answers again", client.Host())
	})
}
