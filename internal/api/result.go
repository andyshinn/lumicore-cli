package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
)

// Result is an answer in two forms: Value has the fields that the CLI knows, and Raw is what the
// device sent, with all fields, for --json.
type Result[T any] struct {
	Value T
	Raw   json.RawMessage
}

// decode reads an answer into T. Every field of T must be in it, or the answer is from something else
// than expected, and zeros would look like values. A field that a device may leave out or set to null
// is a pointer or has omitempty.
func decode[T any](c *Client, answer *Response) (Result[T], error) {
	result := Result[T]{Raw: answer.Body}
	if json.Unmarshal(answer.Body, &result.Value) != nil || !complete(answer.Body, reflect.TypeFor[T]()) {
		return Result[T]{}, badAnswer(c)
	}
	return result, nil
}

func badAnswer(c *Client) error {
	return &AnswerError{
		Code: "bad_answer", Host: c.host,
		Text: "sent something else than expected. Is it a Lumicore device?",
	}
}

// complete tells whether valid JSON has all fields of a type, also in structs and lists within it.
func complete(value json.RawMessage, t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		return string(value) == "null" || complete(value, t.Elem())
	}
	if string(bytes.TrimSpace(value)) == "null" {
		return false
	}
	if reflect.PointerTo(t).Implements(reflect.TypeFor[json.Unmarshaler]()) {
		return true
	}
	switch t.Kind() {
	case reflect.Slice:
		var items []json.RawMessage
		if json.Unmarshal(value, &items) != nil {
			return true // []byte, which is a string
		}
		for _, item := range items {
			if !complete(item, t.Elem()) {
				return false
			}
		}
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if json.Unmarshal(value, &fields) != nil {
			return false
		}
		for i := range t.NumField() {
			field := t.Field(i)
			name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
			switch {
			case field.Anonymous && name == "":
				if !complete(value, field.Type) {
					return false
				}
				continue
			case !field.IsExported() || name == "-":
				continue
			case name == "":
				name = field.Name
			}
			inner, found := fields[name]
			if !found || string(inner) == "null" {
				if field.Type.Kind() != reflect.Pointer && !strings.Contains(options, "omitempty") {
					return false
				}
			} else if !complete(inner, field.Type) {
				return false
			}
		}
	}
	return true
}

func get[T any](ctx context.Context, c *Client, path string) (Result[T], error) {
	answer, err := c.Do(ctx, Request{Method: http.MethodGet, Path: path})
	if err != nil {
		return Result[T]{}, err
	}
	return decode[T](c, answer)
}

// sendJSON sends a value as JSON. T is the type of the answer.
func sendJSON[T any](ctx context.Context, c *Client, method, path string, value any) (Result[T], error) {
	body, err := json.Marshal(value)
	if err != nil {
		return Result[T]{}, err
	}
	answer, err := c.Do(ctx, Request{
		Method: method, Path: path, Body: body,
		Header: http.Header{"Content-Type": {"application/json"}},
	})
	if err != nil {
		return Result[T]{}, err
	}
	return decode[T](c, answer)
}
