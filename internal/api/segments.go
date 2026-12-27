package api

import (
	"context"
	"net/http"
	"strconv"
)

// Segment is the answer of GET and PATCH /segments/{n}.
type Segment struct {
	// Effect is nil while a live script runs (§5.9 of the firmware's design).
	Effect *string `json:"effect"`
	Params Object  `json:"params"`
	Error  *string `json:"error"` // of the script

	// These are only there with a live script, or after one has failed.
	Live      *bool  `json:"live"`
	Hash      string `json:"hash,omitempty"`
	LiveError string `json:"live_error,omitempty"`
}

// SegmentPatch is a change of a segment. What is nil stays as it is.
type SegmentPatch struct {
	Effect *string `json:"effect,omitempty"`
	Params Object  `json:"params,omitempty"`
	// TransitionMS is for this change only.
	TransitionMS *int `json:"transition_ms,omitempty"`
}

func segmentPath(n int) string { return Path("segments", strconv.Itoa(n)) }

// Segment reads the effect of a segment and its parameters.
func (c *Client) Segment(ctx context.Context, n int) (Result[Segment], error) {
	return get[Segment](ctx, c, segmentPath(n))
}

// PatchSegment changes a segment and returns the new one. The device does all of it or nothing.
func (c *Client) PatchSegment(ctx context.Context, n int, patch SegmentPatch) (Result[Segment], error) {
	return sendJSON[Segment](ctx, c, http.MethodPatch, segmentPath(n), patch)
}
