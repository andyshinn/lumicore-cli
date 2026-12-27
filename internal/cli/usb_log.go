package cli

import (
	"time"

	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

const (
	tokenTime  = 30 * time.Second // it comes at the start and 10 s later
	buttonTime = time.Minute
)

// USBTokenCmd is "usb token".
type USBTokenCmd struct {
	usbPort
	NoReset bool `help:"Do not restart the device. Hold its button for a second instead."`
}

// Help is shown with --help.
func (*USBTokenCmd) Help() string {
	return "The device restarts, because it shows its token at the start. Only the token goes to stdout."
}

// Run prints the token. It is the only command that does.
func (c *USBTokenCmd) Run(app *App) error {
	port, err := c.choose(app)
	if err != nil {
		return err
	}
	conn, err := app.env.USB.Open(port)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	wait := tokenTime
	if c.NoReset {
		wait = buttonTime
		app.Out.Note("Hold the button of the device for a second")
	} else if err := conn.Reset(app.Ctx); err != nil {
		return err
	}
	token, err := conn.Token(app.Ctx, wait)
	if err != nil {
		return err
	}
	return app.Out.Result(map[string]string{"token": string(token)}, func(t *output.Text) {
		t.Line("%s", string(token))
	})
}

// USBLogCmd is "usb log".
type USBLogCmd struct {
	usbPort
	Reset     bool `help:"Restart the device first, to see the log from the start."`
	ShowToken bool `help:"Do not hide the token."`
}

// Run shows the log until Ctrl-C.
func (c *USBLogCmd) Run(app *App) error {
	port, err := c.choose(app)
	if err != nil {
		return err
	}
	conn, err := app.env.USB.Open(port)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if c.Reset {
		if err := conn.Reset(app.Ctx); err != nil {
			return err
		}
	}
	for {
		event, err := conn.Next(app.Ctx, 0)
		if err != nil {
			return err
		}
		line, ok := event.(serial.LogLine)
		if !ok {
			continue // Improv's packets are not text
		}
		text := line.String()
		if c.ShowToken {
			text = line.WithToken()
		}
		if err := app.Out.Event(map[string]string{"line": text}, func(t *output.Text) { t.Line("%s", text) }); err != nil {
			return err
		}
	}
}
