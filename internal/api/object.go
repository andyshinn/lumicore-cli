package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Object is a JSON object that keeps the order of its fields and the digits of its numbers. It is for
// what has names that this program does not know, such as the parameters of an effect.
type Object []Field

// Field is one field of an Object.
type Field struct {
	Name  string
	Value json.RawMessage
}

// Get returns the value of a field, nil if it is missing.
func (o Object) Get(name string) json.RawMessage {
	for _, field := range o {
		if field.Name == name {
			return field.Value
		}
	}
	return nil
}

// Set changes a field, or adds it at the end.
func (o *Object) Set(name string, value json.RawMessage) {
	for i := range *o {
		if (*o)[i].Name == name {
			(*o)[i].Value = value
			return
		}
	}
	*o = append(*o, Field{name, value})
}

// UnmarshalJSON reads an object.
func (o *Object) UnmarshalJSON(text []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(text))
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start != json.Delim('{') {
		return errors.New("must be an object")
	}
	*o = Object{}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		*o = append(*o, Field{name.(string), value})
	}
	if _, err = decoder.Token(); errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// MarshalJSON writes the object.
func (o Object) MarshalJSON() ([]byte, error) {
	out := []byte{'{'}
	for i, field := range o {
		if i > 0 {
			out = append(out, ',')
		}
		name, err := json.Marshal(field.Name)
		if err != nil {
			return nil, err
		}
		out = append(append(append(out, name...), ':'), field.Value...)
	}
	return append(out, '}'), nil
}
