package api

import (
	"context"
	"net/http"
	"strconv"
)

// Relays is the answer of GET /relays.
type Relays struct {
	Relays []Relay `json:"relays"`
}

// Relay is the answer of GET and PATCH /relays/{n}.
type Relay struct {
	Name string `json:"name"`
	Mode string `json:"mode"`
	On   bool   `json:"on"`
	// Target differs from On while a delay runs.
	Target bool `json:"target"`
}

// Relays lists the relays. Their numbers are their places in the list, from 0.
func (c *Client) Relays(ctx context.Context) (Result[Relays], error) {
	return get[Relays](ctx, c, "/relays")
}

// SetRelay switches a manual relay. It does not wait for a delay.
func (c *Client) SetRelay(ctx context.Context, n int, on bool) (Result[Relay], error) {
	body := struct {
		On bool `json:"on"`
	}{on}
	return sendJSON[Relay](ctx, c, http.MethodPatch, Path("relays", strconv.Itoa(n)), body)
}
