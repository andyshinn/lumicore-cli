package cli

import (
	"errors"
	"strconv"
	"strings"
)

// Types of options that several commands use. Kong reads them with UnmarshalText.

// OnOff is "on" or "off".
type OnOff bool

// UnmarshalText reads the value.
func (v *OnOff) UnmarshalText(text []byte) error {
	switch string(text) {
	case "on":
		*v = true
	case "off":
		*v = false
	default:
		return errors.New("must be on or off")
	}
	return nil
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// Brightness is 0 to 255, or a percentage of it.
type Brightness int

// UnmarshalText reads the value.
func (v *Brightness) UnmarshalText(text []byte) error {
	number, percent := strings.CutSuffix(string(text), "%")
	limit := 255
	if percent {
		limit = 100
	}
	n, err := strconv.Atoi(number)
	if err != nil || n < 0 || n > limit {
		return errors.New("must be from 0 to 255, or from 0% to 100%")
	}
	if percent {
		n = (n*255 + 50) / 100
	}
	*v = Brightness(n)
	return nil
}
