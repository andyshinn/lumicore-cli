package api

import (
	"context"
	"net/http"
	"strconv"
	"time"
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

func segmentPath(n int, more ...string) string {
	return Path(append([]string{"segments", strconv.Itoa(n)}, more...)...)
}

// Segment reads what a segment shows. It does not wait long, because effect dev asks each second.
func (c *Client) Segment(ctx context.Context, n int) (Result[Segment], error) {
	answer, err := c.Do(ctx, Request{Method: http.MethodGet, Path: segmentPath(n), Timeout: 5 * time.Second})
	if err != nil {
		return Result[Segment]{}, err
	}
	return decode[Segment](c, answer)
}

// PatchSegment changes a segment and returns the new one. The device does all of it or nothing.
func (c *Client) PatchSegment(ctx context.Context, n int, patch SegmentPatch) (Result[Segment], error) {
	return sendJSON[Segment](ctx, c, http.MethodPatch, segmentPath(n), patch)
}
