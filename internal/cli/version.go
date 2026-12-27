package cli

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
)

// VersionCmd is "version".
type VersionCmd struct{}

type versionResult struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Device   any    `json:"device"` // null if none was chosen or it does not answer
}

// Run shows the version. A device that does not answer is only a warning: the command is there to find
// out what is wrong.
func (*VersionCmd) Run(app *App) error {
	result := versionResult{Version: app.env.Version, Platform: runtime.GOOS + "/" + runtime.GOARCH}
	firmware := ""
	client, err := app.Client()
	if err == nil {
		ctx, cancel := context.WithTimeout(app.Ctx, 5*time.Second)
		defer cancel()
		info, infoErr := client.Info(ctx)
		if err = infoErr; err == nil {
			firmware = info.Value.Version
			result.Device = map[string]string{"host": client.Host(), "id": info.Value.ID, "version": firmware}
		} else if app.Ctx.Err() == nil && ctx.Err() != nil {
			err = errors.New(client.Host() + " does not answer")
		}
	}
	var choice *profile.Error
	if err != nil && (!errors.As(err, &choice) || choice.Code != "no_host") {
		if app.Ctx.Err() != nil {
			return err
		}
		app.Out.Warn("no firmware version: %s", explain(err).Message)
	}
	return app.Out.Result(result, func(t *output.Text) {
		t.Line("lumicore %s (%s)", result.Version, result.Platform)
		if firmware != "" {
			t.Line("firmware %s (%s)", firmware, client.Host())
		}
	})
}
