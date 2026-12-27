package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/release"
)

// firmwareFlags choose what is installed, and what happens to what is on the board.
type firmwareFlags struct {
	Version string `help:"Install this release, also an older one." placeholder:"VERSION" xor:"release"`
	Pre     bool   `help:"Install the newest release, also a pre-release." xor:"release"`
	Dir     string `help:"Install the release in this folder." placeholder:"FOLDER" xor:"release"`
	Erase   bool   `xor:"erase" help:"Erase everything first, also Wi-Fi, token, settings and effects."`
	Keep    bool   `xor:"erase" help:"Keep Wi-Fi, token, settings and effects. Only if Lumicore is on the board already."`
}

// check finds wrong options without the network.
func (f *firmwareFlags) check() error {
	if f.Version != "" {
		if _, err := release.ParseVersion(f.Version); err != nil {
			return output.Usage("--version: %v", err)
		}
	}
	return nil
}

// find opens the release: the latest one if no option says another. Its files are read once the chip is known.
func (f *firmwareFlags) find(app *App) (*release.Release, error) {
	if err := f.check(); err != nil {
		return nil, err
	}
	if f.Dir == "" {
		return app.release(f.Version, f.Pre)
	}
	found, err := release.Folder(f.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &output.Error{
			Exit: output.ExitError, Code: "bad_release", Message: fmt.Sprintf("there is no %s in %s", release.ManifestName, f.Dir),
			Hint: "--dir takes a folder with all files of a firmware release.",
		}
	}
	return found, err
}

// mustErase asks what to do with what is on the board, unless an option says it.
func (f *firmwareFlags) mustErase(app *App, port string) (bool, error) {
	if f.Keep {
		return false, nil
	}
	if !f.Erase {
		if !app.Out.Interactive() {
			return false, output.Usage("--erase or --keep is needed: --erase removes everything from the board, and --keep keeps Wi-Fi, token and settings")
		}
		app.Out.Note("Erase the board if other firmware was on it. Keep what is there if this is an update of Lumicore.")
		for {
			answer, err := app.Out.Ask(app.Ctx, "Erase or keep Wi-Fi, token, settings and effects? (erase/keep)", "")
			if err != nil {
				return false, err
			}
			switch strings.ToLower(answer) {
			case "keep", "k":
				return false, nil
			case "erase", "e":
				return true, nil
			}
		}
	}
	return true, app.Confirm("Erase everything on the board at %s, also Wi-Fi, token, settings and effects?", port)
}

// USBFlashCmd is "usb flash".
type USBFlashCmd struct {
	usbPort
	firmwareFlags
}

type flashResult struct {
	Port      string `json:"port"`
	ID        string `json:"id"`
	Chip      string `json:"chip"`
	FlashSize int64  `json:"flash_size"`
	Version   string `json:"version"`
	Erased    bool   `json:"erased"`
}

// Run installs the firmware.
func (c *USBFlashCmd) Run(app *App) error {
	port, err := c.choose(app)
	if err != nil {
		return err
	}
	firmware, err := c.find(app)
	if err != nil {
		return err
	}
	erase, err := c.mustErase(app, port)
	if err != nil {
		return err
	}
	result, err := flashBoard(app, port, firmware, erase)
	if err != nil {
		return err
	}
	return app.Out.Result(result, func(t *output.Text) {
		t.Line("Installed Lumicore %s on %s (%s)", result.Version, result.ID, result.Chip)
		if erase {
			t.Line("To connect it to Wi-Fi: lumicore usb wifi --port %s", port)
		}
	})
}

// flashBoard writes a release to the board and starts it. All files are there and checked before the board is changed.
func flashBoard(app *App, port string, firmware *release.Release, erase bool) (*flashResult, error) {
	app.Out.Note("Connecting to the board")
	chip, err := flash.Open(app.Ctx, app.env.USB.Flash, port, app.flashLog())
	if err != nil {
		return nil, err
	}
	defer chip.Close()
	parts, err := firmware.Chip(chip.Model)
	if err != nil {
		return nil, err
	}
	image, err := flash.NewImage(parts, func(file release.File) ([]byte, error) { return app.readRelease(firmware, file) })
	if err != nil {
		return nil, err
	}
	if err := chip.Check(image); err != nil {
		return nil, err
	}
	if err := write(app, chip, image, erase); err != nil {
		const broken = "The firmware on the board is not complete, so it may not start. Run the command again."
		var failed *flash.Error
		if errors.As(err, &failed) {
			failed.Hint = broken
		} else {
			app.Out.Warn("%s", broken) // Ctrl-C
		}
		return nil, err
	}
	return &flashResult{port, chip.ID, chip.Model, chip.FlashSize, firmware.Version, erase}, nil
}

func write(app *App, chip *flash.Chip, image *flash.Image, erase bool) error {
	if erase {
		app.Out.Note("Erasing")
		if err := chip.Erase(app.Ctx); err != nil {
			return err
		}
	}
	app.Out.Note("Writing, which takes about a minute")
	bar := app.Out.Progress("Writing", image.Bytes())
	defer bar.Done()
	return chip.Write(app.Ctx, image, bar.Set)
}

// flashLog is the log of the library, for --debug.
func (a *App) flashLog() func(string) {
	if a.Debug {
		return a.Out.Debug
	}
	return nil
}
