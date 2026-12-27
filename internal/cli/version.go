package cli

import (
	"errors"
	"runtime"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
)

// VersionCmd is "version".
type VersionCmd struct{}

type versionResult struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"` // empty if unknown, like Date
	Date     string `json:"date"`   // of the commit
	Platform string `json:"platform"`
	Device   any    `json:"device"` // null if none was chosen or it does not answer
}

// Run shows the version. A device that does not answer is only a warning: the command is there to find
// out what is wrong.
func (*VersionCmd) Run(app *App) error {
	result := versionResult{
		Version: app.env.Version, Commit: app.env.Commit, Date: app.env.Date,
		Platform: runtime.GOOS + "/" + runtime.GOARCH,
	}
	firmware := ""
	client, err := app.Client()
	var choice *profile.Error
	if errors.As(err, &choice) && choice.Code == "no_host" {
		err = nil // the version of this program is enough
	}
	if err != nil {
		return err
	}
	if client != nil {
		info, err := client.InfoWithin(app.Ctx, 5*time.Second)
		var network *api.NetworkError
		switch {
		case err == nil:
			firmware = info.Value.Version
			result.Device = map[string]string{"host": client.Host(), "id": info.Value.ID, "version": firmware}
		case app.Ctx.Err() != nil:
			return err
		case errors.As(err, &network) && network.Timeout:
			app.Out.Warn("no firmware version: %s does not answer", client.Host())
		default:
			app.Out.Warn("no firmware version: %s", explain(err).Message)
		}
	}
	return app.Out.Result(result, func(t *output.Text) {
		t.Line("lumicore %s (%s)", result.Version, result.Platform)
		if result.Commit != "" {
			t.Line("commit %s, %s", result.Commit, result.Date)
		}
		if firmware != "" {
			t.Line("firmware %s (%s)", firmware, client.Host())
		}
	})
}
