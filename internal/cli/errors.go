package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
	"github.com/andyshinn/lumicore-cli/internal/release"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

const tokenHint = "Give it with --token-file or LUMICORE_TOKEN, or store it with: lumicore profile add"

// explain turns any error into what the user sees, with its exit code (§3 of the design).
func explain(err error) *output.Error {
	var done *output.Error
	var refused *api.Error
	var network *api.NetworkError
	var wrongDevice *api.WrongDeviceError
	var badAnswer *api.AnswerError
	var choice *profile.Error
	var onSerial *serial.Error
	var flashing *flash.Error
	var firmware *release.Error
	switch {
	case errors.As(err, &done):
		return done
	case errors.Is(err, context.Canceled):
		return &output.Error{Exit: output.ExitInterrupted, Code: "interrupted", Message: "interrupted"}
	case errors.Is(err, api.ErrNoToken):
		return &output.Error{Exit: output.ExitToken, Code: "no_token", Message: err.Error(), Hint: tokenHint}
	case errors.As(err, &refused):
		e := &output.Error{
			Exit: output.ExitRefused, Code: refused.Code, Message: refused.Message,
			Key: refused.Key, Line: refused.Line,
		}
		if refused.Code == "not_found" && refused.Message == noResource {
			e.Message = "the firmware of the device does not have this function"
			e.Hint = "See its version with: lumicore device info"
		}
		switch refused.Status {
		case http.StatusUnauthorized:
			e.Exit, e.Hint = output.ExitToken, tokenHint
		case http.StatusPreconditionFailed:
			e.Exit = output.ExitConflict
		}
		return e
	case errors.As(err, &network):
		return &output.Error{Exit: output.ExitUnreachable, Code: "unreachable", Message: network.Error()}
	case errors.As(err, &wrongDevice):
		return &output.Error{
			Exit: output.ExitError, Code: "wrong_device", Message: wrongDevice.Error(),
			Hint: "If you replaced the device, add its profile again. Otherwise look for its new address.",
		}
	case errors.As(err, &badAnswer):
		return &output.Error{Exit: output.ExitError, Code: badAnswer.Code, Message: badAnswer.Error()}
	case errors.As(err, &firmware):
		return &output.Error{Exit: output.ExitError, Code: firmware.Code, Message: firmware.Message}
	case errors.As(err, &choice):
		exit := output.ExitUsage
		if choice.Code == "invalid_token" {
			exit = output.ExitToken
		}
		return &output.Error{Exit: exit, Code: choice.Code, Message: choice.Message, Hint: choice.Hint}
	case errors.As(err, &onSerial):
		exit := output.ExitUnreachable
		switch onSerial.Code {
		case "too_long":
			exit = output.ExitUsage
		case "improv_error", "scan_failed":
			exit = output.ExitRefused
		}
		return &output.Error{Exit: exit, Code: onSerial.Code, Message: onSerial.Message, Hint: onSerial.Hint}
	case errors.Is(err, serial.ErrNotJoined):
		return &output.Error{
			Exit: output.ExitRefused, Code: "wifi_failed", Message: err.Error(),
			Hint: "Check the name and the password. The device only sees networks at 2.4 GHz.",
		}
	case errors.As(err, &flashing):
		exit := output.ExitError
		if flashing.Code == "no_bootloader" {
			exit = output.ExitUnreachable
		}
		return &output.Error{Exit: exit, Code: flashing.Code, Message: flashing.Message, Hint: flashing.Hint}
	}
	return &output.Error{Exit: output.ExitError, Code: "error", Message: err.Error()}
}

// notFound puts the name into the error for something that the device does not have, with what to do about
// it. Other errors stay as they are.
func notFound(err error, hint, format string, args ...any) error {
	var refused *api.Error
	if !isNotFound(err) || !errors.As(err, &refused) {
		return err
	}
	return &output.Error{Exit: output.ExitRefused, Code: refused.Code, Message: fmt.Sprintf(format, args...), Hint: hint}
}

func isNotFound(err error) bool {
	var refused *api.Error
	return errors.As(err, &refused) && refused.Code == "not_found" && refused.Message != noResource
}

// noResource is the message of the device for a URL that its firmware does not know.
const noResource = "no such resource"
