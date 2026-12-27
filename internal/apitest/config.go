package apitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

const (
	maxConfigBody = 4096
	maxRelays     = 4
)

// Config is what GET /config answers. Its fields are in the order of the device.
type Config struct {
	DeviceName       string        `json:"device_name"`
	Hostname         string        `json:"hostname"`
	MDNSEnabled      bool          `json:"mdns_enabled"`
	PixelType        string        `json:"pixel_type"`
	ColorOrder       string        `json:"color_order"`
	WhitePosition    string        `json:"white_position"`
	DataPin          int           `json:"data_pin"`
	ClockPin         int           `json:"clock_pin"`
	LEDCount         int           `json:"led_count"`
	ButtonPin        int           `json:"button_pin"`
	CurrentLimitMA   int           `json:"current_limit_ma"`
	ChannelMA        int           `json:"channel_ma"`
	BrightnessFactor int           `json:"brightness_factor"`
	Relays           []RelayConfig `json:"relays"`
}

// RelayConfig is one in Config. Which fields are there depends on the mode.
type RelayConfig struct {
	Name          string  `json:"name"`
	Pin           int     `json:"pin"`
	Mode          string  `json:"mode"`
	ActiveLow     bool    `json:"active_low"`
	OpenDrain     bool    `json:"open_drain"`
	MinIntervalMS int     `json:"min_interval_ms"`
	Boot          *string `json:"boot,omitempty"`
	PulseMS       *int    `json:"pulse_ms,omitempty"`
	SettleMS      *int    `json:"settle_ms,omitempty"`
	OffDelayMS    *int    `json:"off_delay_ms,omitempty"`
}

func newConfig() Config {
	settle, delay := 50, 1000
	return Config{
		DeviceName: "Lumicore", Hostname: "lumicore", MDNSEnabled: true, PixelType: "ws2812", ColorOrder: "grb",
		WhitePosition: "auto", DataPin: 16, ClockPin: -1, LEDCount: 60, CurrentLimitMA: 400, ChannelMA: 20, BrightnessFactor: 100,
		Relays: []RelayConfig{{Name: "Strip power", Pin: 12, Mode: "light", MinIntervalMS: 1000, SettleMS: &settle, OffDelayMS: &delay}},
	}
}

func configRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/config", handle: func(d *Device, _ Request) response { return tagged(d.Config, d.Config) }},
		{method: http.MethodPut, path: "/config", auth: true, limit: maxConfigBody, handle: putConfig},
	}
}

func etag(config Config) string {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(config)
	hash := fnv.New64a()
	_, _ = hash.Write(bytes.TrimSuffix(text.Bytes(), []byte("\n")))
	return fmt.Sprintf(`"%016x"`, hash.Sum64())
}

func tagged(config Config, body any) response {
	answer := ok(body)
	answer.header = http.Header{"Etag": {etag(config)}, "Access-Control-Expose-Headers": {"ETag"}}
	return answer
}

func putConfig(d *Device, r Request) response {
	fields, bad := parseObject(r.Body)
	if bad != nil {
		return *bad
	}
	next := Config{
		MDNSEnabled: d.Config.MDNSEnabled, WhitePosition: d.Config.WhitePosition, CurrentLimitMA: d.Config.CurrentLimitMA,
		ChannelMA: d.Config.ChannelMA, BrightnessFactor: d.Config.BrightnessFactor, Relays: []RelayConfig{},
	}
	seen := map[string]bool{}
	for _, f := range fields {
		seen[f.name] = true
		if bad := configField(f, &next); bad != nil {
			return *bad
		}
	}
	for _, key := range []string{"device_name", "hostname", "pixel_type", "color_order", "data_pin", "clock_pin", "led_count", "button_pin"} {
		if !seen[key] {
			return keyFailure(http.StatusBadRequest, "missing_key", "this field is required", key)
		}
	}
	if key := configError(next); key != "" {
		return keyFailure(http.StatusBadRequest, "invalid_value", "this value cannot work on this device", key)
	}
	if match, given := r.Header["If-Match"]; given && !allows(match[0], etag(d.Config)) {
		return failure(http.StatusPreconditionFailed, "config_changed", "the config is not the one in If-Match, read it again")
	}
	d.Config = next
	inUse := d.power.inUse
	inUse.BrightnessFactor = next.BrightnessFactor // at once
	return tagged(next, struct {
		Config          Config `json:"config"`
		RestartRequired bool   `json:"restart_required"`
	}{next, !reflect.DeepEqual(inUse, next)})
}

func allows(header, tag string) bool {
	if header == "*" {
		return true
	}
	for one := range strings.SplitSeq(header, ",") {
		if strings.TrimSpace(one) == tag {
			return true
		}
	}
	return false
}

func configField(f field, next *Config) *response {
	switch f.name {
	case "device_name":
		return f.text(&next.DeviceName)
	case "hostname":
		return f.text(&next.Hostname)
	case "mdns_enabled":
		return f.boolean(&next.MDNSEnabled)
	case "pixel_type":
		return f.oneOf([]string{"ws2812", "sk6812_rgbw", "apa102", "ws2814"}, &next.PixelType)
	case "color_order":
		return f.oneOf([]string{"rgb", "rbg", "grb", "gbr", "brg", "bgr"}, &next.ColorOrder)
	case "white_position":
		return f.oneOf([]string{"auto", "first", "second", "third", "last"}, &next.WhitePosition)
	case "data_pin":
		return f.integer(0, 255, &next.DataPin)
	case "clock_pin":
		return f.integer(-1, 255, &next.ClockPin)
	case "led_count":
		return f.integer(1, 1000, &next.LEDCount)
	case "button_pin":
		return f.integer(-1, 255, &next.ButtonPin)
	case "current_limit_ma":
		return f.integer(0, 100000, &next.CurrentLimitMA)
	case "channel_ma":
		return f.integer(1, 255, &next.ChannelMA)
	case "brightness_factor":
		return f.integer(1, 100, &next.BrightnessFactor)
	case "relays":
		return configRelays(f, &next.Relays)
	}
	return f.unknown()
}

func configRelays(f field, out *[]RelayConfig) *response {
	var items []json.RawMessage
	if json.Unmarshal(f.value, &items) != nil || f.value[0] != '[' {
		return refuse(keyFailure(http.StatusBadRequest, "invalid_type", "must be an array", f.key))
	}
	if len(items) > maxRelays {
		return refuse(keyFailure(http.StatusBadRequest, "too_many", fmt.Sprintf("at most %d relays", maxRelays), f.key))
	}
	for i, item := range items {
		one := field{key: fmt.Sprintf("%s[%d]", f.key, i), value: item}
		fields, bad := one.object()
		if bad != nil {
			return bad
		}
		relay, bad := configRelay(one.key, fields)
		if bad != nil {
			return bad
		}
		*out = append(*out, relay)
	}
	return nil
}

func configRelay(key string, fields []field) (RelayConfig, *response) {
	r := RelayConfig{Mode: "manual", MinIntervalMS: 1000}
	for _, f := range fields {
		if f.name == "mode" {
			if bad := f.oneOf([]string{"manual", "light"}, &r.Mode); bad != nil {
				return r, bad
			}
		}
	}
	boot, pulse, settle, delay := "off", 0, 50, 1000
	manualOnly, lightOnly := []string{"boot", "pulse_ms"}, []string{"settle_ms", "off_delay_ms"}
	other := lightOnly
	if r.Mode == "light" {
		other = manualOnly
		r.SettleMS, r.OffDelayMS = &settle, &delay
	} else {
		r.Boot, r.PulseMS = &boot, &pulse
	}
	seen := map[string]bool{}
	for _, f := range fields {
		seen[f.name] = true
		var bad *response
		switch {
		case slices.Contains(other, f.name):
			bad = refuse(keyFailure(http.StatusBadRequest, "wrong_mode", "not used in mode "+r.Mode, f.key))
		case f.name == "name":
			bad = f.text(&r.Name)
		case f.name == "pin":
			bad = f.integer(0, 255, &r.Pin)
		case f.name == "active_low":
			bad = f.boolean(&r.ActiveLow)
		case f.name == "open_drain":
			bad = f.boolean(&r.OpenDrain)
		case f.name == "min_interval_ms":
			bad = f.integer(0, 60000, &r.MinIntervalMS)
		case f.name == "boot":
			bad = f.oneOf([]string{"off", "on", "restore"}, &boot)
		case f.name == "pulse_ms":
			bad = f.integer(0, 60000, &pulse)
		case f.name == "settle_ms":
			bad = f.integer(0, 5000, &settle)
		case f.name == "off_delay_ms":
			bad = f.integer(0, 600000, &delay)
		case f.name != "mode":
			bad = f.unknown()
		}
		if bad != nil {
			return r, bad
		}
	}
	for _, name := range []string{"name", "pin"} {
		if !seen[name] {
			return r, refuse(keyFailure(http.StatusBadRequest, "missing_key", "this field is required", key+"."+name))
		}
	}
	return r, nil
}

func (f field) text(out *string) *response {
	if f.value[0] != '"' || json.Unmarshal(f.value, out) != nil {
		return refuse(keyFailure(http.StatusBadRequest, "invalid_type", "must be a string", f.key))
	}
	return nil
}

var hostname = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,30}[A-Za-z0-9])?$`)

// configError returns the key of the first value that cannot work. The rules for pins are
// those of config_error in the firmware for a classic ESP32. Pins that a board reserves are not here.
func configError(c Config) string {
	// Flash, and those that do not exist or cannot be outputs.
	bad := func(pin int) bool {
		return pin < 0 || (pin >= 6 && pin <= 11) || pin == 24 || (pin >= 28 && pin <= 31) || pin >= 34
	}
	switch {
	case c.DeviceName == "" || len(c.DeviceName) > 32:
		return "device_name"
	case !hostname.MatchString(c.Hostname):
		return "hostname"
	case bad(c.DataPin):
		return "data_pin"
	case (c.PixelType == "apa102" || c.ClockPin != -1) && bad(c.ClockPin), c.PixelType == "apa102" && c.ClockPin == c.DataPin:
		return "clock_pin"
	}
	used := []int{c.DataPin}
	if c.PixelType == "apa102" {
		used = append(used, c.ClockPin) // other types do not use it, also if it is set
	}
	for i, relay := range c.Relays {
		if bad(relay.Pin) || relay.Pin == 1 || relay.Pin == 3 || slices.Contains(used, relay.Pin) {
			return fmt.Sprintf("relays[%d].pin", i)
		}
		used = append(used, relay.Pin)
	}
	noButton := bad(c.ButtonPin) && (c.ButtonPin < 34 || c.ButtonPin > 39) || c.ButtonPin == 1 || c.ButtonPin == 3
	if c.ButtonPin != -1 && (noButton || slices.Contains(used, c.ButtonPin)) {
		return "button_pin"
	}
	return ""
}
