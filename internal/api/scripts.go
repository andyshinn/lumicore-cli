package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
)

// Scripts of effects, stored (§6.5 of the firmware's design) and live (§5.9).

// FindEffect looks for an effect in the list. found is false if it is not there.
func (c *Client) FindEffect(ctx context.Context, slug string) (effect Result[EffectEntry], found bool, err error) {
	list, err := c.Effects(ctx)
	if err != nil {
		return effect, false, err
	}
	at := slices.IndexFunc(list.Value.Effects, func(e EffectEntry) bool { return e.Slug == slug })
	if at < 0 {
		return effect, false, nil
	}
	var entries struct {
		Effects []json.RawMessage `json:"effects"`
	}
	if err := json.Unmarshal(list.Raw, &entries); err != nil {
		return effect, false, err
	}
	return Result[EffectEntry]{Value: list.Value.Effects[at], Raw: entries.Effects[at]}, true, nil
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
func (c *Client) PutScript(ctx context.Context, slug string, source []byte) (Result[EffectEntry], error) {
	return sendScript[EffectEntry](ctx, c, Request{Path: Path("effects", slug), Body: source})
}

// DeleteScript deletes a stored script.
func (c *Client) DeleteScript(ctx context.Context, slug string) error {
	_, err := c.Do(ctx, Request{Method: http.MethodDelete, Path: Path("effects", slug), Auth: true})
	return err
}

// RunLive runs a script on a segment without storing it, or keeps it if it runs already. It takes the light
// from whatever is there. So it never sends twice: a later try could take it from somebody who has selected
// something in between.
func (c *Client) RunLive(ctx context.Context, n int, source []byte) (Result[Segment], error) {
	return sendScript[Segment](ctx, c, Request{Path: segmentPath(n, "live"), Body: source, Once: true})
}

// EndLive ends the live script, if there is one, whoever has started it. So it never sends twice either.
func (c *Client) EndLive(ctx context.Context, n int) error {
	_, err := c.Do(ctx, Request{Method: http.MethodDelete, Path: segmentPath(n, "live"), Auth: true, Once: true})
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
