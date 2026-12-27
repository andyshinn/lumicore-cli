package api

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestComplete(t *testing.T) {
	type inner struct {
		N int `json:"n"`
	}
	type answer struct {
		Required int             `json:"required"`
		Pointer  *inner          `json:"pointer"`
		Omit     int             `json:"omit,omitempty"`
		OmitIn   inner           `json:"omit_in,omitempty"`
		List     []inner         `json:"list,omitempty"`
		Raw      json.RawMessage `json:"raw,omitempty"`
	}
	for body, want := range map[string]bool{
		`{"required":0}`:    true,
		`{}`:                false,
		`{"required":null}`: false,

		`{"required":0,"pointer":null,"omit":null,"omit_in":null,"list":null,"raw":null}`:                 true,
		`{"required":0,"pointer":{"n":0},"omit":0,"omit_in":{"n":0},"list":[{"n":0}],"raw":{"x":[null]}}`: true,

		// What is there must be complete.
		`{"required":0,"pointer":{}}`:        false,
		`{"required":0,"omit_in":{}}`:        false,
		`{"required":0,"list":[{"n":0},{}]}`: false,
		`{"required":0,"list":[null]}`:       false,
	} {
		if got := complete(json.RawMessage(body), reflect.TypeFor[answer]()); got != want {
			t.Errorf("%s: got %v", body, got)
		}
	}
}
