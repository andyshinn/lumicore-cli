package api

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
)

// Presets is the answer of GET /presets.
type Presets struct {
	Presets []json.RawMessage `json:"presets"`
}

// Preset is a preset as GET and PUT /presets have it.
type Preset struct {
	Name         string `json:"name"`
	TransitionMS *int   `json:"transition_ms"`
	// Segments is nil if the stored preset is damaged.
	Segments *[]PresetSegment `json:"segments"`
}

// PresetSegment is what a preset does with a segment.
type PresetSegment struct {
	Effect string `json:"effect"`
	Params Object `json:"params"`
}

// Segments is the answer of POST /presets/{name}/apply.
type Segments struct {
	Segments []Segment `json:"segments"`
}

// Presets lists the presets. The list itself is the first result, its entries are the second one.
func (c *Client) Presets(ctx context.Context) (json.RawMessage, []Result[Preset], error) {
	list, err := get[Presets](ctx, c, "/presets")
	if err != nil {
		return nil, nil, err
	}
	presets := make([]Result[Preset], len(list.Value.Presets))
	for i, entry := range list.Value.Presets {
		if presets[i], err = decode[Preset](c, &Response{Body: entry}); err != nil {
			return nil, nil, err
		}
	}
	return list.Raw, presets, nil
}

// SavePreset saves what is selected now, with a transition time or nil. It replaces a preset with that name.
func (c *Client) SavePreset(ctx context.Context, name string, transitionMS *int) (Result[Preset], error) {
	body := struct {
		TransitionMS *int `json:"transition_ms"`
	}{transitionMS}
	return sendJSON[Preset](ctx, c, http.MethodPut, Path("presets", name), body)
}

// CopyPreset stores an entry of the list under another name, with everything that is in it.
// It only succeeds if the device answers with exactly that, so that the old one can be deleted.
func (c *Client) CopyPreset(ctx context.Context, preset Result[Preset], name string) (Result[Preset], error) {
	var entry Object
	if err := json.Unmarshal(preset.Raw, &entry); err != nil {
		return Result[Preset]{}, err
	}
	entry = slices.DeleteFunc(entry, func(f Field) bool { return f.Name == "name" })
	// Not with json.Marshal: it writes < as \u003c, which can make the preset too large.
	body, err := entry.MarshalJSON()
	if err != nil {
		return Result[Preset]{}, err
	}
	answer, err := c.Do(ctx, Request{
		Method: http.MethodPut, Path: Path("presets", name), Body: body,
		Header: http.Header{"Content-Type": {"application/json"}},
	})
	if err != nil {
		return Result[Preset]{}, err
	}
	stored, err := decode[Preset](c, answer)
	if err == nil && (stored.Value.Name != name || !hasFields(stored.Raw, entry)) {
		err = &AnswerError{Code: "bad_answer", Host: c.host, Text: "did not answer with the preset " + name + " as it was sent"}
	}
	return stored, err
}

// hasFields tells whether an object has all these fields with the same values.
func hasFields(object json.RawMessage, fields Object) bool {
	var got Object
	if json.Unmarshal(object, &got) != nil {
		return false
	}
	for _, field := range fields {
		var is, want any
		if json.Unmarshal(got.Get(field.Name), &is) != nil || json.Unmarshal(field.Value, &want) != nil || !reflect.DeepEqual(is, want) {
			return false
		}
	}
	return true
}

// DeletePreset deletes a preset. The light does not change.
func (c *Client) DeletePreset(ctx context.Context, name string) error {
	_, err := c.Do(ctx, Request{Method: http.MethodDelete, Path: Path("presets", name)})
	return err
}

// ApplyPreset shows a preset. transitionMS is for this change only, nil for the usual time.
func (c *Client) ApplyPreset(ctx context.Context, name string, transitionMS *int) (Result[Segments], error) {
	body := struct {
		TransitionMS *int `json:"transition_ms,omitempty"`
	}{transitionMS}
	return sendJSON[Segments](ctx, c, http.MethodPost, Path("presets", name, "apply"), body)
}
