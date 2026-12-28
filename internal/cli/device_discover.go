package cli

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/discover"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// DeviceDiscoverCmd is "device discover".
type DeviceDiscoverCmd struct {
	Wait *time.Duration `help:"Look for this long, such as 30s, also after devices have answered." placeholder:"TIME"`
}

// From one question to a time that nobody means.
const shortestWait, longestWait = time.Second, 10 * time.Minute

// Help is shown with --help.
func (*DeviceDiscoverCmd) Help() string {
	return "Devices are found with mDNS. This takes 3 seconds, or longer if the first answer comes late, up to 10. A device that is slow or restarts in that time can be missing: --wait looks for longer. Several can have the same name, and a host name can move from one to " +
		"another: only the ID says which device it is."
}

const macPermission = "macOS: the app in which this runs may need permission, in System Settings > Privacy & Security > Local Network."

// Run looks for devices and lists them. To find none is a result, not an error.
func (c *DeviceDiscoverCmd) Run(app *App) error {
	var wait time.Duration
	if c.Wait != nil {
		if wait = *c.Wait; wait < shortestWait || wait > longestWait {
			return output.Usage("--wait must be from 1s to 10m")
		}
	}
	var log discover.Log
	if app.Debug {
		log = func(format string, args ...any) { app.Out.Debug(fmt.Sprintf(format, args...)) }
	}
	if wait == 0 {
		app.Out.Note("Looking for devices...")
	} else {
		app.Out.Note("Looking for devices for %s...", wait)
	}
	devices, err := app.env.Browse(app.Ctx, wait, log)
	if err != nil {
		return app.cannotLook(err)
	}
	addresses := map[string]netip.Addr{}
	for _, d := range devices {
		if other, found := addresses[d.ID]; found && other != d.Address {
			app.Out.Warn("%s and %s both say that they are device %s. One of them is out of date or not honest", other, d.Address, d.ID)
		}
		addresses[d.ID] = d.Address
	}
	err = app.Out.Result(map[string]any{"devices": devices}, func(t *output.Text) {
		if len(devices) == 0 {
			t.Line("No devices found")
			return
		}
		t.Table("NAME", "ID", "ADDRESS", "HOST", "VERSION")
		for _, d := range devices {
			t.Row(d.Name, d.ID, address(d), d.Host, d.Version)
		}
		t.Line("")
		t.Line("To store one as a profile:")
		for i, name := range profileNames(devices) {
			t.Line("  lumicore profile add %s --host %s", name, address(devices[i]))
		}
	})
	if err == nil && len(devices) == 0 {
		app.whyNone(wait)
	} else if err == nil && wait == 0 {
		app.Out.Note("If one is missing, look for longer: lumicore device discover --wait 30s")
	}
	return err
}

func (a *App) whyNone(wait time.Duration) {
	again := "Try it again."
	if wait == 0 {
		again = "Try it again, with --wait 30s."
	}
	a.Out.Note("Possible reasons:")
	a.Out.Note("- The device is off, or not in this Wi-Fi yet.")
	a.Out.Note("- It is in another network than this computer, such as one for guests. mDNS does not go from one to the other.")
	a.Out.Note("- The Wi-Fi loses or delays mDNS when it is busy. %s", again)
	a.Out.Note("- A firewall or VPN on this computer, or the router, blocks mDNS (UDP port 5353).")
	a.Out.Note("- mdns_enabled is off in the config of the device. Its address, from the router for example, still works with --host.")
	if a.env.OS == "darwin" {
		a.Out.Note("- %s", macPermission)
	}
}

func (a *App) cannotLook(err error) error {
	var notSent *discover.SendError
	if !errors.As(err, &notSent) && !errors.Is(err, discover.ErrNoNetwork) {
		return err
	}
	e := &output.Error{Exit: output.ExitUnreachable, Code: "unreachable", Message: err.Error()}
	if notSent != nil && a.env.OS == "darwin" {
		e.Hint = macPermission // without it, sending fails with "no route to host"
	}
	return e
}

// address is what --host takes.
func address(d discover.Device) string {
	if d.Port == 80 {
		return d.Address.String()
	}
	return net.JoinHostPort(d.Address.String(), strconv.Itoa(int(d.Port)))
}

// profileNames makes a different name for each device that is safe to paste into a shell, whatever it is called.
func profileNames(devices []discover.Device) []string {
	names := make([]string, len(devices))
	count := map[string]int{}
	for i, d := range devices {
		words := strings.FieldsFunc(strings.ToLower(d.Name), func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < '0' || r > '9')
		})
		name := strings.Join(words, "-")
		if len(name) > 40 { // the whole name can have 64 characters
			name = strings.TrimRight(name[:40], "-")
		}
		if name == "" {
			name = "lumicore"
		}
		names[i] = name
		count[name]++
	}
	used := map[string]bool{}
	for i, d := range devices {
		base := names[i]
		name := base
		if count[base] > 1 || used[name] {
			name = base + "-" + d.ID[len(d.ID)-4:]
		}
		for n := 1; used[name]; n++ {
			name = base + "-" + d.ID
			if n > 1 {
				name += "-" + strconv.Itoa(n)
			}
		}
		names[i], used[name] = name, true
	}
	return names
}
