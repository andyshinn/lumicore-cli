package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
)

// Result is an answer in two forms: Value has the fields that the CLI knows, and Raw is what the
// device sent, with all fields, for --json.
type Result[T any] struct {
	Value T
	Raw   json.RawMessage
}

func decode[T any](c *Client, answer *Response) (Result[T], error) {
	result := Result[T]{Raw: answer.Body}
	if !bytes.HasPrefix(bytes.TrimSpace(answer.Body), []byte("{")) || json.Unmarshal(answer.Body, &result.Value) != nil {
		return Result[T]{}, &AnswerError{
			Code: "bad_answer", Host: c.host,
			Text: "sent something else than expected. Is it a Lumicore device?",
		}
	}
	return result, nil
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
