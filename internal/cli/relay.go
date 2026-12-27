package cli

import (
	"strconv"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// RelayCmd is the noun "relay".
type RelayCmd struct {
	List RelayListCmd `cmd:"" aliases:"ls" help:"List the relays."`
	Set  RelaySetCmd  `cmd:"" aliases:"s" help:"Switch a relay that does not follow the light."`
}

// RelayListCmd is "relay list".
type RelayListCmd struct{}

// Run lists the relays.
func (*RelayListCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	list, err := client.Relays(app.Ctx)
	if err != nil {
		return err
	}
	return app.Out.Result(list.Raw, func(t *output.Text) {
		if len(list.Value.Relays) == 0 {
			t.Line("The device has no relays")
			return
		}
		t.Table("Relay", "Name", "Mode", "State")
		for i, relay := range list.Value.Relays {
			t.Row(strconv.Itoa(i), relay.Name, relay.Mode, relayState(relay))
		}
	})
}

// RelaySetCmd is "relay set".
type RelaySetCmd struct {
	Relay int   `arg:"" name:"n" help:"Number of the relay, from 0."`
	Power OnOff `arg:"" name:"on|off" help:"on or off." values:"on,off"`
}

// Run switches the relay.
func (c *RelaySetCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	relay, err := client.SetRelay(app.Ctx, c.Relay, bool(c.Power))
	if err != nil {
		return notFound(err, "See: lumicore relay list", "there is no relay %d", c.Relay)
	}
	return app.Out.Result(relay.Raw, func(t *output.Text) {
		t.Line("%s: %s", relay.Value.Name, relayState(relay.Value))
	})
}

func relayState(r api.Relay) string {
	if r.On != r.Target {
		return onOff(r.On) + ", soon " + onOff(r.Target)
	}
	return onOff(r.On)
}
