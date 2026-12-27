package api

import (
	"context"
	"net/http"
)

const statePath = "/state"

// State is the answer of GET and PATCH /state.
type State struct {
	On          bool `json:"on"`
	Brightness  int  `json:"brightness"`
	TargetFPS   int  `json:"target_fps"`
	Transitions struct {
		SwitchMS  int    `json:"switch_ms"`
		ValueMS   int    `json:"value_ms"`
		Interrupt string `json:"interrupt"`
		Dither    string `json:"dither"`
	} `json:"transitions"`
}

// StatePatch is a change of the state. What is nil stays as it is.
type StatePatch struct {
	On          *bool             `json:"on,omitempty"`
	Brightness  *int              `json:"brightness,omitempty"`
	TargetFPS   *int              `json:"target_fps,omitempty"`
	Transitions *TransitionsPatch `json:"transitions,omitempty"`
	// TransitionMS is for this change only.
	TransitionMS *int `json:"transition_ms,omitempty"`
}

// TransitionsPatch is the part of a StatePatch with the settings of transitions.
type TransitionsPatch struct {
	SwitchMS  *int    `json:"switch_ms,omitempty"`
	ValueMS   *int    `json:"value_ms,omitempty"`
	Interrupt *string `json:"interrupt,omitempty"`
	Dither    *string `json:"dither,omitempty"`
}

// State reads power, brightness, frame rate and transitions.
func (c *Client) State(ctx context.Context) (Result[State], error) {
	return get[State](ctx, c, statePath)
}

// PatchState changes the state and returns the new one. The device does all of it or nothing.
func (c *Client) PatchState(ctx context.Context, patch StatePatch) (Result[State], error) {
	return sendJSON[State](ctx, c, http.MethodPatch, statePath, patch)
}
