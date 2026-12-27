package cli

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// ledFlags are the fields of the config that a new device needs. In a terminal, those that are missing are asked for.
type ledFlags struct {
	PixelType  *string `help:"Type of the LEDs, such as ws2812." placeholder:"TYPE"`
	DataPin    *int    `help:"GPIO of the data line." placeholder:"GPIO"`
	ClockPin   *int    `help:"GPIO of the clock line, for types that have one, such as apa102." placeholder:"GPIO"`
	LEDCount   *int    `name:"led-count" help:"Number of LEDs." placeholder:"N"`
	ColorOrder *string `help:"Order of the colors, such as grb." placeholder:"ORDER"`
}

// ledOption is a field of the config with a value from an option, as text.
type ledOption struct{ key, value string }

func (o ledOption) flag() string { return strings.ReplaceAll(o.key, "_", "-") }

// The questions, in their order: the type of the LEDs often decides the order of the colors.
var ledQuestions = []struct {
	key, prompt string
	ifRefused   bool // most devices do not need it, and only they know
}{
	{"pixel_type", "Type of the LEDs", false},
	{"data_pin", "GPIO of the data line", false},
	{"clock_pin", "GPIO of the clock line", true},
	{"led_count", "Number of LEDs", false},
	{"color_order", "Order of the colors", false},
}

// ledPrompt is the question for a field, or empty if it has none.
func ledPrompt(key string) string {
	for _, q := range ledQuestions {
		if q.key == key {
			return q.prompt
		}
	}
	return ""
}

var pixelType = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// given returns the options that are there. It finds what is wrong with any firmware and chip, because the device can
// only say so when it is set up already. Which types and pins there are, only the device knows.
func (f *ledFlags) given() ([]ledOption, error) {
	var given []ledOption
	if f.PixelType != nil {
		if !pixelType.MatchString(*f.PixelType) {
			return nil, output.Usage("--pixel-type: %q is not a type of LEDs, such as ws2812", *f.PixelType)
		}
		given = append(given, ledOption{"pixel_type", *f.PixelType})
	}
	if f.DataPin != nil {
		if *f.DataPin < 0 {
			return nil, output.Usage("--data-pin: %d is not a GPIO", *f.DataPin)
		}
		given = append(given, ledOption{"data_pin", strconv.Itoa(*f.DataPin)})
	}
	if f.ClockPin != nil {
		if *f.ClockPin < -1 { // -1 is none
			return nil, output.Usage("--clock-pin: %d is not a GPIO", *f.ClockPin)
		}
		given = append(given, ledOption{"clock_pin", strconv.Itoa(*f.ClockPin)})
	}
	if f.LEDCount != nil {
		if *f.LEDCount < 1 {
			return nil, output.Usage("--led-count must be at least 1")
		}
		given = append(given, ledOption{"led_count", strconv.Itoa(*f.LEDCount)})
	}
	if f.ColorOrder != nil {
		letters := []byte(*f.ColorOrder)
		slices.Sort(letters)
		if string(letters) != "bgr" {
			return nil, output.Usage("--color-order must be the letters r, g and b in some order, such as grb")
		}
		given = append(given, ledOption{"color_order", *f.ColorOrder})
	}
	return given, nil
}

// ledConfig is what the device has saved.
type ledConfig struct {
	PixelType  string `json:"pixel_type"`
	DataPin    int    `json:"data_pin"`
	LEDCount   int    `json:"led_count"`
	ColorOrder string `json:"color_order"`
}

// setLEDs changes the config of the device, and restarts it if that is needed. It also saves if nothing is different,
// because the device then says whether an earlier change still waits for a restart.
func (s *setup) setLEDs(client *api.Client) (*ledConfig, error) {
	config, err := readConfig(s.app, client)
	if err != nil {
		return nil, err
	}
	for _, option := range s.leds {
		old, found := config.values[option.key]
		if !found {
			return nil, unknownField(option.key, config.document)
		}
		value, err := likeOld(option.key, option.value, old)
		if err != nil {
			return nil, err
		}
		if err := config.set(option.key, value); err != nil {
			return nil, err
		}
	}
	for _, q := range ledQuestions {
		if q.ifRefused || !s.app.Out.Interactive() || slices.ContainsFunc(s.leds, func(o ledOption) bool { return o.key == q.key }) {
			continue
		}
		if err := s.askField(config, q.key); err != nil {
			return nil, err
		}
	}
	saved, err := config.save(s.app, client)
	for err != nil {
		s.refused = refusedLED(config, err)
		if s.refused == "" || !s.app.Out.Interactive() {
			return nil, err
		}
		s.app.Out.Note("The device refused this: %s: %s", s.refused, explain(err).Message)
		if err := s.askField(config, s.refused); err != nil {
			return nil, err
		}
		saved, err = config.save(s.app, client)
	}
	s.refused = ""
	if saved.Value.RestartRequired {
		if _, err := restart(s.app, client); err != nil {
			e := *explain(err)
			e.Message = "the config was saved, but the restart failed: " + e.Message
			return nil, &e
		}
	}
	now := saved.Value.Config
	return &ledConfig{now.PixelType, now.DataPin, now.LEDCount, now.ColorOrder}, nil
}

// refusedLED returns the field of ledQuestions that an error of the device is about, or an empty text. If a pin is used
// twice, the device names the other use, such as relays[0].pin or button_pin.
func refusedLED(config *deviceConfig, err error) string {
	var refused *api.Error
	if !errors.As(err, &refused) || !refused.InBody() || refused.Key == nil {
		return ""
	}
	key := *refused.Key
	if ledPrompt(key) != "" {
		return key
	}
	if !strings.HasSuffix(key, "pin") {
		return ""
	}
	for _, l := range config.leaves() {
		if l.key != key {
			continue
		}
		for _, pin := range []string{"data_pin", "clock_pin"} {
			if value, found := config.values[pin]; found && sameValue(l.value, value) {
				return pin
			}
		}
	}
	return ""
}

// askField asks for a field until the answer has its type. An empty answer keeps the value.
func (s *setup) askField(config *deviceConfig, key string) error {
	old := config.values[key]
	for {
		answer, err := s.app.Out.Ask(s.app.Ctx, ledPrompt(key), plainValue(old))
		if err != nil {
			return err
		}
		value, err := likeOld(key, answer, old)
		if err != nil {
			s.app.Out.Note("%s", err.Error())
			continue
		}
		for i := range s.leds {
			if s.leds[i].key == key {
				s.leds[i].value = answer // for the command to go on
			}
		}
		return config.set(key, value)
	}
}
