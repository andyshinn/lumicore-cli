package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/release"
)

const (
	project       = "lumicore"
	maxImage      = 32 << 20 // the largest flash
	updateTimeout = 3 * time.Minute
)

// DeviceUpdateCmd is "device update".
type DeviceUpdateCmd struct {
	Version string `help:"Install this release, also an older one." placeholder:"VERSION" xor:"image"`
	Pre     bool   `help:"Install the newest release, also a pre-release." xor:"image"`
	File    string `help:"Install the app image in this file." placeholder:"PATH" xor:"image"`
}

// Help is shown with --help.
func (*DeviceUpdateCmd) Help() string {
	return "Without an option it installs the latest release, if that is not older than what runs. The device " +
		"tries out new firmware for 30 seconds. If it crashes or cannot be reached, the device goes back to " +
		"the previous one, and the exit code is 7."
}

type firmware struct {
	Version string `json:"version"`
	Build   string `json:"build"`
	Slot    string `json:"slot"`
}

func firmwareOf(i api.Info) firmware {
	return firmware{Version: i.Version, Build: i.Firmware.Build, Slot: i.Firmware.Slot}
}

type updateResult struct {
	Updated bool     `json:"updated"` // false if there was nothing to do
	ID      string   `json:"id"`
	From    firmware `json:"from"`
	To      firmware `json:"to"`
}

// Run installs firmware and waits until the device keeps it.
func (c *DeviceUpdateCmd) Run(app *App) error {
	var data []byte
	var image release.Image
	var err error
	if c.File != "" {
		if data, err = readImage(c.File); err != nil {
			return err
		}
		if image, err = parseImage(data); err != nil {
			return err
		}
	}
	client, err := app.TokenClient()
	if err != nil {
		return err
	}
	before, err := look(app.Ctx, app, client)
	if err != nil {
		return err
	}
	if !before.Firmware.Confirmed {
		return &output.Error{
			Exit: output.ExitRefused, Code: "not_confirmed",
			Message: "the device started new firmware a moment ago and is still trying it out. It takes no update until " +
				"that has been reachable for 30 seconds. Try again then",
		}
	}
	// Before a download, and because the device can close the connection of a refused upload early.
	if err := client.CheckToken(app.Ctx); err != nil {
		return err
	}
	if c.File == "" {
		from, err := c.find(app, before.Info)
		if err != nil {
			return err
		}
		if from == nil {
			return printNoUpdate(app, before.Info, "")
		}
		chip, err := from.Chip(before.Chip.Model)
		if err != nil {
			return err
		}
		part, err := chip.Part(release.App)
		if err != nil {
			return err
		}
		if data, err = app.readRelease(from, part.File); err != nil {
			return err
		}
		if image, err = parseImage(data); err != nil {
			return err
		}
	}
	if image.Chip != before.Chip.Model {
		return &output.Error{
			Exit: output.ExitRefused, Code: "wrong_chip",
			Message: fmt.Sprintf("the image is for the chip %s, but the device has %s", image.Chip, before.Chip.Model),
		}
	}
	if image.Build == before.Firmware.Build {
		return printNoUpdate(app, before.Info, image.Build)
	}

	app.Out.Note("%s runs %s, build %s in %s. Sending build %s, %d KB", client.Host(), before.Version,
		before.Firmware.Build, before.Firmware.Slot, image.Build, len(data)>>10)
	after, err := install(app, client, before, data, image.Build)
	if err != nil {
		return err
	}
	result := updateResult{Updated: true, ID: after.ID, From: firmwareOf(before.Info), To: firmwareOf(after)}
	return app.Out.Result(result, func(t *output.Text) {
		t.Line("Updated: %s runs %s, build %s in %s", client.Host(), result.To.Version, result.To.Build, result.To.Slot)
	})
}

// find returns the release to install, or nil if the device runs a newer one and none was asked for.
func (c *DeviceUpdateCmd) find(app *App, running api.Info) (*release.Release, error) {
	if c.Version != "" {
		if _, err := release.ParseVersion(c.Version); err != nil {
			return nil, output.Usage("--version: %v", err)
		}
	}
	found, err := app.release(c.Version, c.Pre)
	if err != nil {
		return nil, err
	}
	if c.Version == "" && release.Compare(found.Version, running.Version) < 0 {
		app.Out.Note("The newest release is %s. To go back to it: lumicore device update --version %s", found.Version, found.Version)
		return nil, nil //nolint:nilnil // said above
	}
	return found, nil
}

func printNoUpdate(app *App, running api.Info, build string) error {
	same := firmwareOf(running)
	return app.Out.Result(updateResult{ID: running.ID, From: same, To: same}, func(t *output.Text) {
		if build != "" {
			t.Line("Nothing to do: the device runs this build already, %s of %s", same.Build, same.Version)
			return
		}
		t.Line("Nothing to do: the device runs %s, which is newer", same.Version)
	})
}

func readImage(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxImage+1))
	if err == nil && len(data) > maxImage {
		err = notFirmware(errors.New("it is too large"))
	}
	return data, err
}

// parseImage finds out what the device would refuse anyway, but before the light has to wait for the upload.
func parseImage(data []byte) (release.Image, error) {
	image, err := release.ParseImage(data)
	if err != nil {
		return image, notFirmware(err)
	}
	if image.Project != project {
		return image, &output.Error{
			Exit: output.ExitRefused, Code: "wrong_project",
			Message: fmt.Sprintf("the image is %q and not Lumicore firmware", image.Project),
		}
	}
	return image, nil
}

func notFirmware(reason error) error {
	return &output.Error{Exit: output.ExitRefused, Code: "not_firmware", Message: "the file is no firmware for an update: " + reason.Error()}
}

func updateError(code, format string, args ...any) error {
	return &output.Error{Exit: output.ExitUpdate, Code: code, Message: fmt.Sprintf(format, args...)}
}

// install uploads an image and waits until the device runs it for good.
func install(app *App, client *api.Client, before sight, image []byte, build string) (api.Info, error) {
	// A download can have taken minutes, in which someone else updated the device.
	latest, err := look(app.Ctx, app, client)
	if err != nil {
		return api.Info{}, err
	}
	if latest.ID != before.ID {
		return api.Info{}, &api.WrongDeviceError{Host: client.Host(), Want: before.ID, Got: latest.ID}
	}
	if latest.Firmware != before.Firmware {
		return api.Info{}, updateError("other_build", "the device was updated by someone else meanwhile. Nothing was sent")
	}
	before = latest

	bar := app.Out.Progress("Uploading", int64(len(image)))
	err = client.Install(app.Ctx, image, bar.Set)
	bar.Done()
	accepted := err == nil
	switch {
	case accepted:
		app.Out.Note("Installed. Waiting for the restart")
	case isUnsure(err):
		// It may have broken after the device had everything.
		app.Out.Note("The connection broke. Checking what the device runs")
	default:
		return api.Info{}, err
	}
	return waitForBuild(app, client, before, build, accepted)
}

func waitForBuild(app *App, client *api.Client, before sight, build string, accepted bool) (api.Info, error) {
	running := false   // the new firmware was seen
	var same time.Time // since when the device answers with the old one
	var after api.Info
	done, err := app.poll(2*time.Second, updateTimeout, func(ctx context.Context) (bool, error) {
		now, err := look(ctx, app, client)
		if err != nil || now.ID != before.ID {
			return false, nil //nolint:nilerr // it does not answer yet
		}
		if now.Firmware.Slot == before.Firmware.Slot {
			switch {
			case now.restartedSince(before) && (accepted || running):
				return false, updateError("rolled_back",
					"rolled back: the new firmware did not work, and the device runs its previous one again, build %s", now.Firmware.Build)
			case now.restartedSince(before):
				return false, updateError("not_updated", "not updated: the device restarted and runs its previous firmware")
			case same.IsZero():
				same = now.answered
			case !accepted && now.answered.Sub(same) >= settleTime:
				return false, updateError("not_updated", "not updated: the connection broke, and the device keeps its firmware. Try again")
			}
			return false, nil
		}
		if now.Firmware.Build != build {
			return false, updateError("other_build", "the device runs another build than the one that was sent: %s", now.Firmware.Build)
		}
		if now.Firmware.Confirmed {
			after = now.Info
			return true, nil
		}
		if !running {
			app.Out.Note("The new firmware runs. The device keeps it once it has been reachable for 30 seconds")
			running = true
		}
		return false, nil
	})
	switch {
	case app.Ctx.Err() != nil:
		return api.Info{}, &output.Error{
			Exit: output.ExitInterrupted, Code: "interrupted",
			Message: "interrupted. The device goes on without this program. See what it runs with: lumicore device info",
		}
	case done || err != nil:
		return after, err
	case !accepted && !running:
		return api.Info{}, updateError("update_unknown", "it is not known whether the device was updated: it does not answer. "+
			"Look later with: lumicore device info")
	}
	return api.Info{}, updateError("not_confirmed", "the new firmware was not confirmed within %v. Without Wi-Fi the device goes back "+
		"to the previous one 10 minutes after the update, or at once if you turn it off and on", updateTimeout)
}
