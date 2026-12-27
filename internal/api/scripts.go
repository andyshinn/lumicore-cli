package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Scripts of effects, stored (§6.5 of the firmware's design) and live (§5.9).

const scriptsPath = "/effects"

// Script is the entry of an effect in the catalog, as far as its script is concerned.
type Script struct {
	Slug    string `json:"slug"`
	Builtin bool   `json:"builtin"`
	Name    string `json:"name"`
	// Version and Hash are nil if the stored file is damaged.
	Version *int `json:"version"`
	// Hash is the SHA-256 of the script in lowercase hex.
	Hash *string `json:"hash"`
}

// FindScript looks for a script in the catalog. found is false if it is not there.
func (c *Client) FindScript(ctx context.Context, slug string) (script Result[Script], found bool, err error) {
	type catalog struct {
		Effects []json.RawMessage `json:"effects"`
	}
	list, err := get[catalog](ctx, c, scriptsPath)
	if err != nil {
		return script, false, err
	}
	for _, entry := range list.Value.Effects {
		script, err = decode[Script](c, &Response{Body: entry})
		if err != nil || script.Value.Slug == slug {
			return script, err == nil, err
		}
	}
	return Result[Script]{}, false, nil
}

// ScriptSource downloads a script, byte for byte.
func (c *Client) ScriptSource(ctx context.Context, slug string) ([]byte, error) {
	answer, err := c.Do(ctx, Request{Method: http.MethodGet, Path: Path("effects", slug, "source")})
	if err != nil {
		return nil, err
	}
	return answer.Body, nil
}

// PutScript stores a script on the device.
func (c *Client) PutScript(ctx context.Context, slug string, source []byte) (Result[Script], error) {
	return sendScript[Script](ctx, c, Request{Path: Path("effects", slug), Body: source})
}

// DeleteScript deletes a stored script.
func (c *Client) DeleteScript(ctx context.Context, slug string) error {
	_, err := c.Do(ctx, Request{Method: http.MethodDelete, Path: Path("effects", slug), Auth: true})
	return err
}

// LiveSegment is a segment, as far as live scripts are concerned.
type LiveSegment struct {
	// Effect is nil while a live script runs.
	Effect *string         `json:"effect"`
	Params json.RawMessage `json:"params"`
	Error  *string         `json:"error"`
	// Live is nil without a live script, and false if it has failed. Then LiveError says why.
	Live      *bool  `json:"live"`
	Hash      string `json:"hash,omitempty"`
	LiveError string `json:"live_error,omitempty"`
}

// LiveSegment reads what a segment shows.
func (c *Client) LiveSegment(ctx context.Context, segment string) (Result[LiveSegment], error) {
	answer, err := c.Do(ctx, Request{Method: http.MethodGet, Path: Path("segments", segment), Timeout: 5 * time.Second})
	if err != nil {
		return Result[LiveSegment]{}, err
	}
	return decode[LiveSegment](c, answer)
}

// RunLive runs a script on a segment without storing it. It takes the light from whatever is selected.
func (c *Client) RunLive(ctx context.Context, segment string, source []byte) (Result[LiveSegment], error) {
	return sendScript[LiveSegment](ctx, c, Request{Path: Path("segments", segment, "live"), Body: source})
}

// KeepLive is RunLive for a script that runs already, so that it does not end. It never sends twice:
// a later try could take the light from somebody who has selected something in between.
func (c *Client) KeepLive(ctx context.Context, segment string, source []byte) (Result[LiveSegment], error) {
	return sendScript[LiveSegment](ctx, c, Request{Path: Path("segments", segment, "live"), Body: source, Once: true})
}

// EndLive ends the live script, if there is one.
func (c *Client) EndLive(ctx context.Context, segment string) error {
	_, err := c.Do(ctx, Request{Method: http.MethodDelete, Path: Path("segments", segment, "live"), Auth: true})
	return err
}

func sendScript[T any](ctx context.Context, c *Client, req Request) (Result[T], error) {
	req.Method, req.Auth = http.MethodPut, true
	req.Header = http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
	answer, err := c.Do(ctx, req)
	if err != nil {
		return Result[T]{}, err
	}
	return decode[T](c, answer)
}

// AboutScript tells whether the device refused the script itself. It would do so each time.
func AboutScript(err error) bool {
	var refused *Error
	return errors.As(err, &refused) &&
		(refused.Status == http.StatusBadRequest || refused.Status == http.StatusRequestEntityTooLarge)
}

// Temporary tells whether the same request can succeed later: the device did not answer, or could not do it now.
func Temporary(err error) bool {
	var refused *Error
	if errors.As(err, &refused) {
		return refused.Status >= http.StatusInternalServerError || refused.Status == http.StatusRequestTimeout
	}
	var network *NetworkError
	return errors.As(err, &network)
}
