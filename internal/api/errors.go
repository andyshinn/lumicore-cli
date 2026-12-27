package api

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrNoToken means that a request needs the token and the client has none. Nothing was sent.
var ErrNoToken = errors.New("this needs the token of the device")

// Error is an error that the device answered with.
type Error struct {
	Status  int
	Code    string // stable; "http_<status>" if the answer was not in the device's format
	Message string
	Key     *string // the field that is wrong. It can be empty: {"": 1}
	Line    int     // in a script, 0 if none
}

func (e *Error) Error() string {
	if e.Key != nil {
		return fmt.Sprintf("%s: %s", *e.Key, e.Message)
	}
	return e.Message
}

// InBody tells whether something in the body was wrong, so that another one could be accepted.
func (e *Error) InBody() bool {
	return e.Status == http.StatusBadRequest || e.Status == http.StatusRequestEntityTooLarge
}

// NetworkError means that there was no complete answer.
type NetworkError struct {
	Host   string
	Reason string
	// Connected is false if no connection was made, so nothing was sent.
	Connected bool
	// Unsure: the request changes something, and the device may have done it.
	Unsure  bool
	Timeout bool
}

func (e *NetworkError) Error() string {
	text := fmt.Sprintf("cannot reach %s: %s", e.Host, e.Reason)
	if e.Connected {
		text = fmt.Sprintf("the connection to %s failed: %s", e.Host, e.Reason)
	}
	if e.Unsure {
		text += " (the change may have been made or not)"
	}
	return text
}

// WrongDeviceError means that another device than expected answers at the address. The token was not
// sent to it.
type WrongDeviceError struct{ Host, Want, Got string }

func (e *WrongDeviceError) Error() string {
	return fmt.Sprintf("%s is device %s, not %s. The token was not sent", e.Host, e.Got, e.Want)
}

// AnswerError is an answer that does not come from the API of a device.
type AnswerError struct {
	Code string // "redirect" or "bad_answer"
	Host string
	Text string
}

func (e *AnswerError) Error() string { return fmt.Sprintf("%s %s", e.Host, e.Text) }
