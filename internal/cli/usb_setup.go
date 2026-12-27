package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
	"github.com/andyshinn/lumicore-cli/internal/release"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

// The steps of "usb setup".
const (
	stepFlash   = "flash"
	stepWifi    = "wifi"
	stepProfile = "profile"
	stepLEDs    = "leds"
)

const (
	rejoinTime = 30 * time.Second // to be back in a network after a start
	reachTime  = 30 * time.Second // for the first answer over the network
)

// USBSetupCmd is "usb setup".
type USBSetupCmd struct {
	usbPort
	firmwareFlags
	wifiFlags
	ledFlags
	Name string   `help:"Name of the new profile." placeholder:"NAME"`
	Skip []string `help:"Steps to leave out: flash, wifi, profile, leds." enum:"flash,wifi,profile,leds" placeholder:"STEP"`
}

// Help is shown with --help.
func (*USBSetupCmd) Help() string {
	return "The password of the network is asked for, or comes from LUMICORE_WIFI_PASSWORD or stdin. " +
		"In a terminal, the options for the LEDs that are not given are asked for at the end. In a script they stay as they are."
}

type setupResult struct {
	Port    string     `json:"port"`
	ID      string     `json:"id,omitempty"` // not known if flash, profile and leds are left out
	Version string     `json:"version"`
	Host    string     `json:"host"`
	Flashed bool       `json:"flashed"`
	Erased  bool       `json:"erased"`
	Profile *string    `json:"profile"`
	LEDs    *ledConfig `json:"leds"` // null if they were left out
}

// setup is a run of the command: first everything that can be asked, then the work.
type setup struct {
	app  *App
	skip []string

	port    string
	release *release.Release
	erase   bool
	wanted  network
	name    string
	old     profile.Profile // of that name, empty if there is none
	leds    []ledOption     // that were given
	refused string          // the field of the LEDs that the device did not take
}

// needsToken tells whether something is done over the network, which needs the token and the id of the board.
func (s *setup) needsToken() bool { return !s.skips(stepProfile) || s.setsLEDs() }

// setsLEDs: without a terminal and without an option there is nothing to do.
func (s *setup) setsLEDs() bool {
	return !s.skips(stepLEDs) && (len(s.leds) > 0 || s.app.Out.Interactive())
}

func (s *setup) skips(step string) bool { return slices.Contains(s.skip, step) }

// Run sets up a device.
func (c *USBSetupCmd) Run(app *App) error {
	s := &setup{app: app, skip: c.Skip}
	if err := s.ask(c); err != nil {
		return err
	}
	result, err := s.work()
	if err != nil {
		return err
	}
	return app.Out.Result(result, func(t *output.Text) {
		t.Line("The device is ready: Lumicore %s at %s", result.Version, result.Host)
		if l := result.LEDs; l != nil {
			t.Line("LEDs: %d of type %s at GPIO %d, color order %s", l.LEDCount, l.PixelType, l.DataPin, l.ColorOrder)
		}
		if result.Profile != nil {
			t.Line("To make it the default: lumicore profile use %s", *result.Profile)
		}
	})
}

func (s *setup) ask(c *USBSetupCmd) (err error) {
	if s.port, err = c.choose(s.app); err != nil {
		return err
	}
	// What is wrong without asking anybody comes first.
	if s.leds, err = c.given(); err != nil {
		return err
	}
	if s.skips(stepLEDs) && len(s.leds) > 0 {
		return output.Usage("--%s cannot be used with --skip %s", s.leds[0].flag(), stepLEDs)
	}
	if err := c.check(); err != nil {
		return err
	}
	if !s.skips(stepProfile) {
		if err := s.askName(c.Name); err != nil {
			return err
		}
	}
	if !s.skips(stepWifi) {
		if s.wanted, err = c.prepare(s.app); err != nil {
			return err
		}
	}
	if !s.skips(stepFlash) {
		if s.release, err = c.find(s.app); err != nil {
			return err
		}
		if s.erase, err = c.mustErase(s.app, s.port); err != nil {
			return err
		}
	}
	return nil
}

func (s *setup) askName(name string) (err error) {
	if name == "" {
		if !s.app.Out.Interactive() {
			return output.Usage("--name is needed: the name of the new profile. Or leave the profile out with --skip profile")
		}
		if name, err = s.app.Out.Ask(s.app.Ctx, "Name of the new profile", "lumicore"); err != nil {
			return err
		}
	}
	if err := profile.CheckName(name); err != nil {
		return err
	}
	known, err := s.app.Profiles()
	if err != nil {
		return err
	}
	s.name = name
	old, found := known.Get(name)
	if !found {
		return nil
	}
	s.old = old
	return s.app.Confirm("Replace the profile %s of %s and its token?", name, old.Host)
}

func (s *setup) work() (*setupResult, error) {
	result := &setupResult{Port: s.port}
	board := serial.Find(s.port, s.app.env.USB.Ports) // before the loader, which lets the port go
	started := false                                  // by the loader, just now
	switch {
	case !s.skips(stepFlash):
		installed, err := flashBoard(s.app, s.port, s.release, s.erase)
		if err != nil {
			return nil, err
		}
		result.ID, result.Flashed, result.Erased, started = installed.ID, true, s.erase, true
	case s.needsToken():
		// The token may only go to the device with this id, and the firmware does not tell it on the port.
		s.app.Out.Note("Reading the id of the board")
		id, err := flash.ReadID(s.app.Ctx, s.app.env.USB.Flash, s.port, s.app.flashLog())
		if err != nil {
			return nil, err
		}
		result.ID, started = id, true
	}
	conn, err := serial.OpenAgain(s.app.Ctx, board, s.app.env.USB.Ports, s.app.env.USB.Open)
	if err != nil {
		return nil, s.goOn(err, stepFlash)
	}
	defer func() { _ = conn.Close() }()

	// The token before Wi-Fi, because a restart would take the device out of the network again. No reset here:
	// the firmware is starting already, and new firmware makes its file system then. It shows the token again
	// after 10 s, so it does not matter if the first time was missed.
	var token api.Token
	if s.needsToken() {
		s.app.Out.Note("Reading the token, which takes a few seconds")
		if token, err = conn.Token(s.app.Ctx, firstStartTime); err != nil {
			return nil, s.goOn(err, stepFlash)
		}
	}
	device, err := identify(s.app, conn, started)
	if err != nil {
		return nil, s.goOn(err, stepFlash)
	}
	result.Version = device.Version
	// Before it gets the password. The system often cannot tell two boards apart, but their logs can.
	if id := conn.Station(); id != "" && result.ID != "" && id != result.ID {
		return nil, s.goOn(serial.Changed(s.port), stepFlash)
	}
	if result.Host, err = s.network(conn); err != nil {
		return nil, s.goOn(err, stepFlash)
	}
	if !s.needsToken() {
		return result, nil
	}
	client, err := s.reach(result, token)
	if err != nil {
		return nil, s.goOn(err, stepFlash, stepWifi)
	}
	if !s.skips(stepProfile) {
		if err := s.store(result, token); err != nil {
			return nil, s.goOn(err, stepFlash, stepWifi)
		}
		result.Profile = &s.name
	}
	if s.setsLEDs() {
		if result.LEDs, err = s.setLEDs(client); err != nil {
			return nil, s.goOn(err, stepFlash, stepWifi, stepProfile)
		}
	}
	return result, nil
}

func (s *setup) network(conn *serial.Conn) (string, error) {
	if !s.skips(stepWifi) {
		joined, err := join(s.app, conn, s.wanted)
		return joined.Host, err
	}
	address, err := conn.Address(s.app.Ctx, rejoinTime)
	if err != nil {
		return "", err
	}
	if address == "" {
		return "", s.noNetwork()
	}
	return hostOf(address)
}

// noNetwork is the error if wifi was left out and is needed. The command to go on must not leave it out again.
func (s *setup) noNetwork() error {
	s.skip = slices.DeleteFunc(slices.Clone(s.skip), func(step string) bool { return step == stepWifi })
	return &output.Error{
		Exit: output.ExitError, Code: "no_network",
		Message: "the device is not in a Wi-Fi network, so the step wifi cannot be left out",
	}
}

// store saves the profile.
func (s *setup) store(result *setupResult, token api.Token) error {
	_, err := s.app.ChangeProfiles(func(now *profile.File) error {
		if err := sameProfile(now, s.name, s.old); err != nil {
			return err
		}
		now.Put(profile.Profile{Name: s.name, Host: result.Host, ID: result.ID, Token: token})
		return nil
	})
	return err
}

// reach returns a client for the device, which has been checked: it is the board on the port, and takes the token. The
// first requests to a device that has just joined can fail.
func (s *setup) reach(result *setupResult, token api.Token) (*api.Client, error) {
	client := s.app.connect(profile.Target{Host: result.Host, Token: token, ID: result.ID})
	client.KeepDevice()
	var silent error
	look := func(ctx context.Context) (bool, error) {
		info, err := client.Info(ctx)
		var network *api.NetworkError
		if errors.As(err, &network) {
			silent = err
			return false, nil
		}
		if err == nil && !strings.EqualFold(info.Value.ID, result.ID) {
			err = &api.WrongDeviceError{Host: result.Host, Want: result.ID, Got: info.Value.ID}
		}
		return err == nil, err
	}
	done, err := look(s.app.Ctx)
	if !done && err == nil {
		done, err = s.app.poll(time.Second, reachTime, look)
	}
	if err != nil {
		return nil, err
	}
	if !done {
		e := *explain(silent)
		e.Hint = "Is this computer in the same network as the device?"
		return nil, &e
	}
	return client, client.CheckToken(s.app.Ctx)
}

// goOn adds the command that does the rest to an error. done are the steps that need not be repeated.
func (s *setup) goOn(err error, done ...string) error {
	e := *explain(err)
	skip := slices.Clone(s.skip)
	for _, step := range done {
		if !slices.Contains(skip, step) {
			skip = append(skip, step)
		}
	}
	happened := ""
	if !s.skips(stepFlash) {
		happened = " The firmware is installed."
	}
	command := "lumicore usb setup --port " + s.port + " --skip " + strings.Join(skip, ",")
	if s.name != "" && slices.Contains(done, stepProfile) {
		happened += " The profile " + s.name + " is stored."
	} else if s.name != "" {
		command += " --name " + s.name
	}
	for _, option := range s.leds {
		if option.key != s.refused {
			command += " --" + option.flag() + "=" + option.value
		}
	}
	if s.refused != "" { // not the same value again, and perhaps it was not given
		command += " --" + ledOption{key: s.refused}.flag() + "=VALUE"
	}
	e.Hint = strings.TrimSpace(e.Hint + happened + " Go on with: " + command)
	return &e
}
