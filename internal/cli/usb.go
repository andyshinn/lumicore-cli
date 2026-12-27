package cli

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

// USBCmd is the noun "usb". Its commands are for the board on a port, and never for the device of a profile.
type USBCmd struct {
	List  USBListCmd  `cmd:"" aliases:"ls" help:"List the serial ports."`
	Flash USBFlashCmd `cmd:"" aliases:"f" help:"Install the firmware."`
	Wifi  USBWifiCmd  `cmd:"" aliases:"w" help:"Connect the device to a Wi-Fi network."`
	Token USBTokenCmd `cmd:"" aliases:"t" help:"Show the token of the device."`
	Log   USBLogCmd   `cmd:"" help:"Show the log of the device until Ctrl-C."`
	Setup USBSetupCmd `cmd:"" aliases:"s" help:"Do everything for a new device: firmware, Wi-Fi and a profile."`
}

// USB is how the commands reach a board. Tests have their own.
type USB struct {
	Ports func() ([]serial.Port, error)
	Open  func(port string) (*serial.Conn, error)
	Flash flash.Connect
}

// usbPort is the option that all of them have.
type usbPort struct {
	Port string `help:"Serial port, if there are several ($$LUMICORE_PORT)." placeholder:"PORT"`
}

// openBoard opens a port, and makes sure that the board on it stays the same.
func openBoard(app *App, port string) (*serial.Conn, error) {
	board := serial.Find(port, app.env.USB.Ports)
	conn, err := app.env.USB.Open(port)
	if err != nil {
		return nil, err
	}
	if err := conn.Expect(board, app.env.USB.Ports); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// noDevice refuses the options for a device in the network. With --host somebody means that device, and the
// board on the port can be another one.
func noDevice(app *App) error {
	if app.Host != "" || app.Profile != "" || app.TokenFile != "" {
		return output.Usage("--host, --profile and --token-file cannot be used here: usb commands are for the board on a serial port")
	}
	return nil
}

// choose returns the port to use. Call it before anything else.
func (p usbPort) choose(app *App) (string, error) {
	if err := noDevice(app); err != nil {
		return "", err
	}
	if p.Port != "" {
		return p.Port, nil
	}
	if port := app.env.Getenv("LUMICORE_PORT"); port != "" {
		return port, nil
	}
	ports, err := app.env.USB.Ports()
	if err != nil {
		return "", err
	}
	switch len(ports) {
	case 0:
		return "", &output.Error{
			Exit: output.ExitUnreachable, Code: "port_not_found", Message: "no board was found on USB",
			Hint: "Some cables only supply power. Some boards need a driver for their USB chip.",
		}
	case 1:
		app.Out.Note("Using the port %s", ports[0].Name)
		return ports[0].Name, nil
	}
	var names []string
	for _, port := range ports {
		names = append(names, port.Name)
	}
	return "", &output.Error{
		Exit: output.ExitUsage, Code: "several_ports",
		Message: "there are several ports: " + strings.Join(names, ", "),
		Hint:    "Choose one with --port or LUMICORE_PORT.",
	}
}

const (
	answerTime     = 12 * time.Second // of firmware that runs, or that was just reset
	firstStartTime = time.Minute      // of new firmware, which makes its file system
)

// identify makes sure that Lumicore runs on the board. If nothing answers, it resets the board once. That must not
// happen while new firmware starts for the first time.
func identify(app *App, conn *serial.Conn, starting bool) (serial.Device, error) {
	wait := answerTime
	if starting {
		wait = firstStartTime
	}
	device, err := conn.Identify(app.Ctx, wait)
	var silent *serial.Error
	if !starting && errors.As(err, &silent) && silent.Code == "no_answer" {
		if err := conn.Reset(app.Ctx); err != nil {
			return device, err
		}
		device, err = conn.Identify(app.Ctx, wait)
	}
	if err == nil && device.Firmware != "Lumicore" {
		err = &output.Error{
			Exit: output.ExitError, Code: "wrong_firmware",
			Message: "the board does not run Lumicore, but " + device.Firmware,
			Hint:    "Install it with: lumicore usb flash",
		}
	}
	return device, err
}

// hostOf takes the address out of the URL that a device sends over Improv.
func hostOf(address string) (string, error) {
	parsed, err := url.Parse(address)
	if err == nil && parsed.Scheme == "http" {
		if host, err := api.ParseHost(parsed.Host); err == nil {
			return host, nil
		}
	}
	return "", &output.Error{Exit: output.ExitError, Code: "bad_answer", Message: "the device sent no valid address, but " + address}
}

// USBListCmd is "usb list".
type USBListCmd struct{}

// Run lists the ports.
func (*USBListCmd) Run(app *App) error {
	if err := noDevice(app); err != nil {
		return err
	}
	ports, err := app.env.USB.Ports()
	if err != nil {
		return err
	}
	if ports == nil {
		ports = []serial.Port{}
	}
	return app.Out.Result(map[string]any{"ports": ports}, func(t *output.Text) {
		if len(ports) == 0 {
			t.Line("No serial ports on USB")
			return
		}
		t.Table("PORT", "USB ID", "PRODUCT")
		for _, p := range ports {
			id := ""
			if p.VID != "" {
				id = p.VID + ":" + p.PID
			}
			t.Row(p.Name, id, p.Product)
		}
	})
}
