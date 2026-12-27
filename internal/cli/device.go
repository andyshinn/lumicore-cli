package cli

import (
	"time"

	"github.com/andyshinn/lumicore-cli/internal/output"
)

// DeviceCmd is the noun "device". Each verb has its own file, except info.
type DeviceCmd struct {
	Info DeviceInfoCmd `cmd:"" aliases:"i" help:"Show what the device is and how it is doing."`

	Discover DeviceDiscoverCmd `cmd:"" aliases:"d" help:"List the devices on the network."`

	Restart DeviceRestartCmd `cmd:"" aliases:"r" help:"Restart the device."`

	Update DeviceUpdateCmd `cmd:"" aliases:"u" help:"Install firmware over Wi-Fi."`
}

// DeviceInfoCmd is "device info".
type DeviceInfoCmd struct{}

// Run shows the answer of GET /info.
func (*DeviceInfoCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	info, err := client.Info(app.Ctx)
	if err != nil {
		return err
	}
	return app.Out.Result(info.Raw, func(t *output.Text) {
		i := info.Value
		confirmed := "confirmed"
		if !i.Firmware.Confirmed {
			confirmed = "on trial"
		}
		t.Field("ID", "%s", i.ID)
		t.Field("Hostname", "%s", i.Network.Hostname)
		t.Field("Address", "%s", i.Network.IP)
		t.Field("Wi-Fi", "%s", i.Network.SSID)
		t.Field("Firmware", "%s, build %s, %s, %s", i.Version, i.Firmware.Build, i.Firmware.Slot, confirmed)
		t.Field("Chip", "%s, %d cores, %d MB flash", i.Chip.Model, i.Chip.Cores, i.FlashSize>>20)
		t.Field("Memory", "%d KB free, lowest %d KB", i.Heap.Free>>10, i.Heap.MinFree>>10)
		t.Field("Running for", "%s", time.Duration(i.UptimeS)*time.Second)
		t.Field("Frames", "%g per second, %d µs to render, %d µs to send", i.Light.FPS, i.Light.RenderUS, i.Light.WireUS)
		limited := ""
		if i.Light.Limited {
			limited = ", limited"
		}
		t.Field("LED current", "about %d mA%s", i.Light.EstimatedMA, limited)
	})
}
