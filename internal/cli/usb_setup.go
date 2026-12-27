package cli

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

// The steps of "usb setup".
const (
	stepFlash   = "flash"
	stepWifi    = "wifi"
	stepProfile = "profile"
)

const (
	rejoinTime = 30 * time.Second // to be back in a network after a start
	tokenTime  = 30 * time.Second
	reachTries = 5
)

// USBSetupCmd is "usb setup".
//
// TODO(C3): the LEDs, with the config code: --pixel-type, --data-pin, --led-count and --color-order.
type USBSetupCmd struct {
	usbPort
	firmwareFlags
	wifiFlags
	Name string   `help:"Name of the new profile." placeholder:"NAME"`
	Skip []string `help:"Steps to leave out: flash, wifi, profile." enum:"flash,wifi,profile" placeholder:"STEP"`
}

// Help is shown with --help.
func (*USBSetupCmd) Help() string {
	return "The password of the network is asked for, or comes from LUMICORE_WIFI_PASSWORD or stdin."
}

type setupResult struct {
	Port    string  `json:"port"`
	ID      string  `json:"id,omitempty"` // not known without flash and profile
	Version string  `json:"version"`
	Host    string  `json:"host"`
	Flashed bool    `json:"flashed"`
	Erased  bool    `json:"erased"`
	Profile *string `json:"profile"`
}

// setup is a run of the command: first everything that can be asked, then the work.
type setup struct {
	app  *App
	skip []string

	port    string
	release flash.Release
	erase   bool
	wanted  network
	name    string
	old     profile.Profile // of that name, empty if there is none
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
		if result.Profile != nil {
			t.Line("To make it the default: lumicore profile use %s", *result.Profile)
		}
	})
}

func (s *setup) ask(c *USBSetupCmd) (err error) {
	if s.port, err = c.choose(s.app); err != nil {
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
		if s.release, err = c.release(); err != nil {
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
	if !s.skips(stepFlash) {
		installed, err := install(s.app, s.port, s.release, s.erase)
		if err != nil {
			return nil, err
		}
		result.ID, result.Flashed, result.Erased = installed.ID, true, s.erase
	}
	conn, err := s.app.env.USB.Open(s.port)
	if err != nil {
		return nil, s.goOn(err, stepFlash)
	}
	defer func() { _ = conn.Close() }()

	// The token before Wi-Fi, because a restart would take the device out of the network again.
	var token api.Token
	if !s.skips(stepProfile) {
		s.app.Out.Note("Reading the token, which takes a few seconds")
		// New firmware is starting already, and makes its file system. That must not be interrupted. It shows
		// the token again after 10 s, so it does not matter if the first time was missed.
		if !result.Flashed {
			if err := conn.Reset(s.app.Ctx); err != nil {
				return nil, s.goOn(err, stepFlash)
			}
		}
		if token, err = conn.Token(s.app.Ctx, tokenTime); err != nil {
			return nil, s.goOn(err, stepFlash)
		}
	}
	device, err := identify(s.app, conn)
	if err != nil {
		return nil, s.goOn(err, stepFlash)
	}
	result.Version = device.Version
	if result.Host, err = s.network(conn); err != nil {
		return nil, s.goOn(err, stepFlash)
	}
	if !s.skips(stepProfile) {
		if result.ID, err = s.store(result, token); err != nil {
			return nil, s.goOn(err, stepFlash, stepWifi)
		}
		result.Profile = &s.name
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
		return "", &output.Error{
			Exit: output.ExitError, Code: "no_network",
			Message: "the device is not in a Wi-Fi network, so the step wifi cannot be left out",
		}
	}
	return hostOf(address)
}

// store checks over the network that the device and its token are the right ones, and saves the profile.
func (s *setup) store(result *setupResult, token api.Token) (id string, err error) {
	info, err := s.reach(result.Host)
	if err != nil {
		return "", err
	}
	if result.ID != "" && info.ID != result.ID {
		return "", &api.WrongDeviceError{Host: result.Host, Want: result.ID, Got: info.ID}
	}
	p := profile.Profile{Name: s.name, Host: result.Host, ID: info.ID, Token: token}
	if err := s.app.connect(profile.Target{Host: p.Host, Token: p.Token, ID: p.ID}).CheckToken(s.app.Ctx); err != nil {
		return "", err
	}
	_, err = s.app.ChangeProfiles(func(now *profile.File) error {
		if err := sameProfile(now, s.name, s.old); err != nil {
			return err
		}
		now.Put(p)
		return nil
	})
	return p.ID, err
}

// reach reads /info. The first requests to a device that has just joined can fail.
func (s *setup) reach(host string) (api.Info, error) {
	client := s.app.connect(profile.Target{Host: host})
	for try := 1; ; try++ {
		info, err := client.Info(s.app.Ctx)
		var network *api.NetworkError
		if err == nil || !errors.As(err, &network) {
			return info.Value, err
		}
		if try == reachTries {
			e := explain(err)
			e.Hint = "Is this computer in the same network as the device?"
			return api.Info{}, e
		}
		select {
		case <-s.app.Ctx.Done():
			return api.Info{}, s.app.Ctx.Err()
		case <-time.After(time.Second):
		}
	}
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
	command := "lumicore usb setup --port " + s.port + " --skip " + strings.Join(skip, ",")
	if s.name != "" {
		command += " --name " + s.name
	}
	e.Hint = strings.TrimSpace(e.Hint + " Go on with: " + command)
	return &e
}
