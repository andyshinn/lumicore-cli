package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
)

// Effects is the answer of GET /effects.
type Effects struct {
	Effects []EffectEntry `json:"effects"`
}

// EffectEntry is an effect in the list.
type EffectEntry struct {
	Slug    string `json:"slug"`
	Builtin bool   `json:"builtin"`
	Name    string `json:"name"`
	// Version and Hash are nil if the stored script is damaged.
	Version *int    `json:"version"`
	Hash    *string `json:"hash"`
}

// Effect is the answer of GET /effects/{slug}.
type Effect struct {
	Slug        string `json:"slug"`
	Builtin     bool   `json:"builtin"`
	Hash        string `json:"hash"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	Attribution string `json:"attribution,omitempty"`
	// TransitionMS is what the script wants, SavedTransitionMS what the user has set. Nil: neither.
	TransitionMS      *int `json:"transition_ms"`
	SavedTransitionMS *int `json:"saved_transition_ms"`
	// Schema is a JSON Schema for the values (§3.9 of the firmware's design).
	Schema struct {
		Properties ParamSchemas `json:"properties"`
	} `json:"schema"`
}

// ParamSchemas are the parameters of an effect, in its order.
type ParamSchemas []ParamSchema

// ParamSchema describes a parameter: JSON Schema, and under x-lumicore what that has no word for.
type ParamSchema struct {
	Key      string          `json:"-"`
	Title    string          `json:"title"`
	Type     string          `json:"type"` // empty for a trigger, which has Const
	Enum     []string        `json:"enum"`
	Const    json.RawMessage `json:"const"`
	Minimum  json.RawMessage `json:"minimum"`
	Maximum  json.RawMessage `json:"maximum"`
	Items    *ParamSchema    `json:"items"` // of a list
	MinItems int             `json:"minItems"`
	MaxItems int             `json:"maxItems"`
	Default  json.RawMessage `json:"default"` // nil for a trigger
	Extra    struct {
		Type      string   `json:"type"`
		Unit      string   `json:"unit"`
		Aliases   []string `json:"aliases"`
		Sentinels []struct {
			Value json.RawMessage `json:"value"`
			Label string          `json:"label"`
		} `json:"sentinels"`
		// Dep: the parameter does something only if another one has a value, or does not have it.
		Dep *struct {
			Key   string          `json:"key"`
			Is    json.RawMessage `json:"is"`
			IsNot json.RawMessage `json:"is_not"`
		} `json:"dep"`
	} `json:"x-lumicore"`
}

// UnmarshalJSON reads the properties of a JSON Schema.
func (p *ParamSchemas) UnmarshalJSON(text []byte) error {
	var properties Object
	if err := json.Unmarshal(text, &properties); err != nil {
		return err
	}
	*p = make(ParamSchemas, len(properties))
	for i, property := range properties {
		if err := json.Unmarshal(property.Value, &(*p)[i]); err != nil {
			return err
		}
		(*p)[i].Key = property.Name
	}
	return nil
}

// Find returns the parameter with a key or an earlier name of it, nil if there is none.
func (p ParamSchemas) Find(key string) *ParamSchema {
	for i := range p {
		if p[i].Key == key || slices.Contains(p[i].Extra.Aliases, key) {
			return &p[i]
		}
	}
	return nil
}

// EffectTiming is the answer of PATCH /effects/{slug}.
type EffectTiming struct {
	Slug              string `json:"slug"`
	SavedTransitionMS *int   `json:"saved_transition_ms"`
}

// Effects lists the effects.
func (c *Client) Effects(ctx context.Context) (Result[Effects], error) {
	return get[Effects](ctx, c, "/effects")
}

// Effect reads an effect and the schema of its parameters.
func (c *Client) Effect(ctx context.Context, slug string) (Result[Effect], error) {
	return get[Effect](ctx, c, Path("effects", slug))
}

// SetEffectTiming saves the user's transition time for an effect. nil removes it.
func (c *Client) SetEffectTiming(ctx context.Context, slug string, ms *int) (Result[EffectTiming], error) {
	body := struct {
		TransitionMS *int `json:"transition_ms"`
	}{ms}
	return sendJSON[EffectTiming](ctx, c, http.MethodPatch, Path("effects", slug), body)
}
