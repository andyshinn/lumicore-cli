package cli

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// document is a JSON object that keeps the order of its fields and values as they were written, also those
// that the CLI does not know.
type document struct {
	names  []string
	values map[string]jsontext.Value
}

// parseDocument reads one object. A field that is there twice is an error, because each reader would take
// another one of the two.
func parseDocument(text []byte) (*document, error) {
	in := jsontext.NewDecoder(bytes.NewReader(text))
	whole, err := in.ReadValue()
	whole = whole.Clone() // the next read uses its memory
	if err == nil {
		if _, more := in.ReadToken(); !errors.Is(more, io.EOF) {
			err = errors.New("there is more after the object")
		}
	}
	if err != nil {
		var syntax *jsontext.SyntacticError
		if errors.As(err, &syntax) {
			line := 1 + bytes.Count(text[:min(int(syntax.ByteOffset), len(text))], []byte("\n"))
			return nil, fmt.Errorf("line %d is not valid JSON: %w", line, syntax.Err)
		}
		if errors.Is(err, io.EOF) {
			return nil, errors.New("there is no JSON in it")
		}
		return nil, fmt.Errorf("this is not valid JSON: %w", err)
	}
	if whole.Kind() != '{' {
		return nil, errors.New("this is not a JSON object")
	}
	d := &document{values: map[string]jsontext.Value{}}
	for name, value := range members(whole) {
		d.names = append(d.names, name)
		d.values[name] = value
	}
	return d, nil
}

// members goes through a valid object in its order.
func members(object jsontext.Value) func(func(string, jsontext.Value) bool) {
	return func(yield func(string, jsontext.Value) bool) {
		in := jsontext.NewDecoder(bytes.NewReader(object))
		_, _ = in.ReadToken()
		for in.PeekKind() != '}' {
			name, err := in.ReadToken()
			if err != nil {
				return
			}
			key := name.String()
			value, err := in.ReadValue()
			if err != nil || !yield(key, value.Clone()) {
				return
			}
		}
	}
}

// set changes a field, or adds it at the end. The value is written as JSON.
func (d *document) set(name string, value any) error {
	text, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, found := d.values[name]; !found {
		d.names = append(d.names, name)
	}
	d.values[name] = text
	return nil
}

// bytes is the object without spaces.
func (d *document) bytes() []byte {
	var out bytes.Buffer
	for i, name := range d.names {
		out.WriteString(map[bool]string{true: "{", false: ","}[i == 0])
		key, _ := json.Marshal(name)
		value := d.values[name].Clone()
		_ = value.Compact()
		out.Write(key)
		out.WriteByte(':')
		out.Write(value)
	}
	if len(d.names) == 0 {
		out.WriteByte('{')
	}
	out.WriteByte('}')
	return out.Bytes()
}

// pretty is the object for people.
func (d *document) pretty() []byte {
	var out bytes.Buffer
	_ = json.Indent(&out, d.bytes(), "", "  ")
	out.WriteByte('\n')
	return out.Bytes()
}

// leaf is a value that contains no others, with its place as the device writes it: relays[0].pin
type leaf struct {
	key   string
	value jsontext.Value
}

func (d *document) leaves() []leaf {
	var all []leaf
	for _, name := range d.names {
		all = append(all, leavesOf(name, d.values[name])...)
	}
	return all
}

func leavesOf(key string, value jsontext.Value) []leaf {
	var all []leaf
	switch value.Kind() {
	case '{':
		for name, inner := range members(value) {
			all = append(all, leavesOf(key+"."+name, inner)...)
		}
	case '[':
		var items []jsontext.Value
		_ = json.Unmarshal(value, &items)
		for i, item := range items {
			all = append(all, leavesOf(fmt.Sprintf("%s[%d]", key, i), item)...)
		}
	}
	if all == nil { // also an empty list
		return []leaf{{key, value}}
	}
	return all
}

// plainValue is a value for people: a string without quotes, all others as JSON.
func plainValue(value jsontext.Value) string {
	var text string
	if value.Kind() == '"' && json.Unmarshal(value, &text) == nil {
		return text
	}
	value = value.Clone()
	_ = value.Compact()
	return string(value)
}

// configChange is one difference of two documents. Old or New is missing if the field is.
type configChange struct {
	Key string         `json:"key"`
	Old jsontext.Value `json:"old,omitempty"`
	New jsontext.Value `json:"new,omitempty"`
}

func (c configChange) String() string {
	show := func(value jsontext.Value) string {
		if value == nil {
			return "(none)"
		}
		return string(value)
	}
	return fmt.Sprintf("%s: %s -> %s", c.Key, show(c.Old), show(c.New))
}

func differences(old, now *document) []configChange {
	changes := []configChange{}
	after := now.leaves()
	index := func(all []leaf, key string) int {
		return slices.IndexFunc(all, func(l leaf) bool { return l.key == key })
	}
	before := old.leaves()
	for _, l := range before {
		if i := index(after, l.key); i < 0 {
			changes = append(changes, configChange{Key: l.key, Old: l.value})
		} else if !sameValue(l.value, after[i].value) {
			changes = append(changes, configChange{l.key, l.value, after[i].value})
		}
	}
	for _, l := range after {
		if index(before, l.key) < 0 {
			changes = append(changes, configChange{Key: l.key, New: l.value})
		}
	}
	return changes
}

// sameValue compares what is meant, not how it is written: 1 and 1.0, or "a" and "\u0061".
func sameValue(a, b jsontext.Value) bool {
	a, b = a.Clone(), b.Clone()
	return a.Canonicalize() == nil && b.Canonicalize() == nil && bytes.Equal(a, b)
}

// withoutComments removes the lines at the start that "config edit" writes there.
func withoutComments(text []byte) []byte {
	text = bytes.TrimPrefix(text, []byte("\ufeff")) // some editors on Windows
	for {
		line, rest, _ := bytes.Cut(text, []byte("\n"))
		trimmed := strings.TrimSpace(string(line))
		if !strings.HasPrefix(trimmed, "//") && (trimmed != "" || len(rest) == 0) {
			return text
		}
		text = rest
	}
}
