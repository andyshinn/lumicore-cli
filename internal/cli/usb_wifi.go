package cli

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

// wifiFlags choose the network. The password has no flag, because others could see it.
type wifiFlags struct {
	SSID string `name:"ssid" help:"Name of the network. Without it you can choose one." placeholder:"NAME"`
}

const passwordEnv = "LUMICORE_WIFI_PASSWORD"

// network is what is known before the device is asked.
type network struct {
	ssid     string
	password string
	given    bool // the password was given, and can be empty
}

// prepare reads what must be known if nobody can be asked, and checks what is given, so that nothing starts
// with less.
func (f *wifiFlags) prepare(app *App) (network, error) {
	n, err := f.read(app)
	if err == nil {
		err = serial.CheckNetwork(n.ssid, n.password)
	}
	return n, err
}

func (f *wifiFlags) read(app *App) (network, error) {
	n := network{ssid: f.SSID, password: app.env.Getenv(passwordEnv)}
	n.given = n.password != ""
	if app.Out.Interactive() {
		return n, nil
	}
	if n.ssid == "" {
		return n, output.Usage("--ssid is needed: the name of the Wi-Fi network")
	}
	if n.given {
		return n, nil
	}
	missing := output.Usage("the password of the network is needed, in %s or as a line on stdin. For a network without one, send an empty line", passwordEnv)
	if app.env.Streams.InTerminal {
		return n, missing
	}
	line, err := bufio.NewReader(io.LimitReader(app.env.Streams.In, 4096)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return n, errors.New("cannot read the password from stdin")
	}
	if line == "" {
		return n, missing
	}
	n.password, n.given = strings.TrimRight(line, "\r\n"), true
	return n, nil
}

// complete asks for what is missing.
func (n network) complete(app *App, conn *serial.Conn) (network, error) {
	secured := true
	if n.ssid == "" {
		chosen, err := chooseNetwork(app, conn)
		if err != nil {
			return n, err
		}
		n.ssid, secured = chosen.SSID, chosen.Secured
	}
	if !secured {
		n.password, n.given = "", true
	}
	if !n.given {
		password, err := app.Out.Secret(app.Ctx, "Password of "+n.ssid+", empty for none")
		if err != nil {
			return n, err
		}
		n.password, n.given = password, true
	}
	return n, nil
}

func chooseNetwork(app *App, conn *serial.Conn) (serial.Network, error) {
	app.Out.Note("Looking for networks")
	found, err := conn.Scan(app.Ctx)
	if err != nil {
		return serial.Network{}, err
	}
	for i, n := range found {
		open := ""
		if !n.Secured {
			open = ", no password"
		}
		app.Out.Note("%3d  %s (%d dBm%s)", i+1, n.SSID, n.RSSI, open)
	}
	if len(found) == 0 {
		app.Out.Note("The device sees no networks")
	}
	for {
		answer, err := app.Out.Ask(app.Ctx, "Number or name of the network", "")
		if err != nil {
			return serial.Network{}, err
		}
		number, notNumber := strconv.Atoi(answer)
		if notNumber == nil && number >= 1 && number <= len(found) {
			return found[number-1], nil
		}
		for _, n := range found {
			if n.SSID == answer {
				return n, nil
			}
		}
		if answer != "" && notNumber != nil {
			return serial.Network{SSID: answer, Secured: true}, nil // it can be hidden
		}
	}
}

// joined is where a device is after it has joined a network.
type joined struct {
	SSID string `json:"ssid"`
	Host string `json:"host"`
}

// join connects the device. With a wrong password it asks again, if somebody can be asked.
func join(app *App, conn *serial.Conn, wanted network) (joined, error) {
	const tries = 3
	for try := 1; ; try++ {
		n, err := wanted.complete(app, conn)
		if err != nil {
			return joined{}, err
		}
		app.Out.Note("Connecting to %s", n.ssid)
		address, err := conn.Join(app.Ctx, n.ssid, n.password)
		if errors.Is(err, serial.ErrNotJoined) && app.Out.Interactive() && try < tries {
			app.Out.Note("The device could not connect. The password can be wrong, or the network is not at 2.4 GHz.")
			wanted.password, wanted.given = "", false
			continue
		}
		var wrong *serial.Error
		if errors.As(err, &wrong) && wrong.Code == "too_long" && app.Out.Interactive() && try < tries {
			app.Out.Note("%s", wrong.Message)
			wanted.password, wanted.given = "", false
			continue
		}
		if err != nil {
			return joined{}, err
		}
		host, err := hostOf(address)
		return joined{SSID: n.ssid, Host: host}, err
	}
}

// USBWifiCmd is "usb wifi".
type USBWifiCmd struct {
	usbPort
	wifiFlags
}

// Help is shown with --help.
func (*USBWifiCmd) Help() string {
	return "The password is asked for, or comes from LUMICORE_WIFI_PASSWORD or stdin. It is not stored on this computer."
}

// Run connects the device.
func (c *USBWifiCmd) Run(app *App) error {
	port, err := c.choose(app)
	if err != nil {
		return err
	}
	wanted, err := c.prepare(app)
	if err != nil {
		return err
	}
	conn, err := app.env.USB.Open(port)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if _, err := identify(app, conn, false); err != nil {
		return err
	}
	result, err := join(app, conn, wanted)
	if err != nil {
		return err
	}
	return app.Out.Result(result, func(t *output.Text) {
		t.Line("The device is in the network %s now, at %s", result.SSID, result.Host)
	})
}
