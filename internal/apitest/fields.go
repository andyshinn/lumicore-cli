package apitest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Strict reading of request bodies, as json_body.cpp in the firmware does it.

type field struct {
	key   string // with where it is, such as "transitions.dither"
	name  string // without
	value json.RawMessage
}

// parseObject reads a body that must be one JSON object. The fields keep their order, because the
// device reports the first error.
func parseObject(body []byte) ([]field, *response) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, refuse(failure(http.StatusBadRequest, "empty_body", "request body is empty"))
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	var object json.RawMessage
	if err := decoder.Decode(&object); err != nil {
		return nil, refuse(failure(http.StatusBadRequest, "invalid_json", "body is not valid JSON: InvalidInput"))
	}
	if object[0] != '{' {
		return nil, refuse(failure(http.StatusBadRequest, "invalid_type", "body must be a JSON object"))
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, refuse(failure(http.StatusBadRequest, "invalid_json", "unexpected data after the JSON object"))
	}
	return fieldsOf(object, ""), nil
}

// fieldsOf splits a valid JSON object.
func fieldsOf(object json.RawMessage, prefix string) []field {
	decoder := json.NewDecoder(bytes.NewReader(object))
	_, _ = decoder.Token()
	var fields []field
	for decoder.More() {
		key, _ := decoder.Token()
		var value json.RawMessage
		_ = decoder.Decode(&value)
		name, _ := key.(string)
		fields = append(fields, field{key: prefix + name, name: name, value: value})
	}
	return fields
}

func refuse(r response) *response { return &r }

func (f field) unknown() *response {
	return refuse(keyFailure(http.StatusBadRequest, "unknown_key", "unknown field", f.key))
}

func (f field) object() ([]field, *response) {
	if f.value[0] != '{' {
		return nil, refuse(keyFailure(http.StatusBadRequest, "invalid_type", "must be an object", f.key))
	}
	return fieldsOf(f.value, f.key+"."), nil
}

func (f field) boolean(out *bool) *response {
	switch string(f.value) {
	case "true":
		*out = true
	case "false":
		*out = false
	default:
		return refuse(keyFailure(http.StatusBadRequest, "invalid_type", "must be true or false", f.key))
	}
	return nil
}

func (f field) integer(low, high int, out *int) *response {
	text := string(f.value)
	if strings.ContainsAny(text, `.eE"[{tfn`) {
		return refuse(keyFailure(http.StatusBadRequest, "invalid_type", "must be an integer", f.key))
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < low || n > high {
		return refuse(keyFailure(http.StatusBadRequest, "out_of_range", fmt.Sprintf("must be from %d to %d", low, high), f.key))
	}
	*out = n
	return nil
}

func (f field) oneOf(names []string, out *string) *response {
	var text string
	if f.value[0] != '"' || json.Unmarshal(f.value, &text) != nil {
		return refuse(keyFailure(http.StatusBadRequest, "invalid_type", "must be a string", f.key))
	}
	if !slices.Contains(names, text) {
		return refuse(keyFailure(http.StatusBadRequest, "invalid_value", "must be one of: "+strings.Join(names, " "), f.key))
	}
	*out = text
	return nil
}
