package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// SegmentCmd is the noun "segment".
type SegmentCmd struct {
	Get SegmentGetCmd `cmd:"" aliases:"g" help:"Show the effect of a segment and its parameters."`
	Set SegmentSetCmd `cmd:"" aliases:"s" help:"Choose an effect and set parameters, in one step."`
}

// SegmentGetCmd is "segment get".
type SegmentGetCmd struct {
	Segment int `arg:"" name:"n" help:"Number of the segment, from 0."`
}

// Run shows the segment.
func (c *SegmentGetCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	segment, err := client.Segment(app.Ctx, c.Segment)
	if err != nil {
		return noSegment(err, c.Segment)
	}
	return app.Out.Result(segment.Raw, func(t *output.Text) { showSegment(t, segment.Value) })
}

// SegmentSetCmd is "segment set".
type SegmentSetCmd struct {
	Segment int      `arg:"" name:"n" help:"Number of the segment, from 0."`
	Effect  *string  `help:"Name of the effect. If it is another one, it starts with its defaults." placeholder:"NAME"`
	Param   []string `short:"p" sep:"none" help:"Set a parameter of the effect. Can be given several times. See: lumicore effect show." placeholder:"KEY=VALUE"`
	Reset   bool     `help:"Set all other parameters to their defaults."`

	TransitionMS *int `name:"transition-ms" help:"Transition time for this change only." placeholder:"MS"`
}

// Run changes the segment.
func (c *SegmentSetCmd) Run(app *App) error {
	if c.Effect == nil && len(c.Param) == 0 && !c.Reset {
		return output.Usage("nothing to change: give at least one of --effect, -p and --reset")
	}
	given, err := splitParams(c.Param)
	if err != nil {
		return err
	}
	client, err := app.Client()
	if err != nil {
		return err
	}
	patch := api.SegmentPatch{Effect: c.Effect, TransitionMS: c.TransitionMS}
	if len(given) > 0 || c.Reset {
		if patch.Params, err = c.params(app, client, given); err != nil {
			return err
		}
	}
	segment, err := client.PatchSegment(app.Ctx, c.Segment, patch)
	if err != nil {
		return noSegment(err, c.Segment)
	}
	return app.Out.Result(segment.Raw, func(t *output.Text) { showSegment(t, segment.Value) })
}

// params gives the values the types that the effect wants.
func (c *SegmentSetCmd) params(app *App, client *api.Client, given []param) (api.Object, error) {
	slug := c.Effect
	if slug == nil {
		segment, err := client.Segment(app.Ctx, c.Segment)
		if err != nil {
			return nil, noSegment(err, c.Segment)
		}
		if slug = segment.Value.Effect; slug == nil {
			if c.Reset {
				return nil, &output.Error{
					Exit: output.ExitError, Code: "no_schema",
					Message: "a live script runs, and only the program that sent it knows its defaults. Nothing was changed",
				}
			}
			return guessParams(segment.Value.Params, given), nil
		}
	}
	effect, err := client.Effect(app.Ctx, *slug)
	if isNotFound(err) {
		// As the device says it if there are no parameters.
		key := "effect"
		return nil, &output.Error{
			Exit: output.ExitRefused, Code: "unknown_effect", Key: &key, Message: "there is no effect " + *slug, Hint: effectHint,
		}
	}
	if err != nil {
		return nil, err
	}
	schema := effect.Value.Schema.Properties
	var params api.Object
	if c.Reset {
		// Choosing the effect that runs already would keep its values.
		for _, p := range schema {
			if p.Default != nil {
				params.Set(p.Key, p.Default)
			}
		}
	}
	return typeParams(*slug, schema, params, given)
}

func noSegment(err error, n int) error {
	return notFound(err, "", "there is no segment %d", n)
}

func showSegment(t *output.Text, s api.Segment) {
	switch {
	case s.Effect != nil:
		t.Field("Effect", "%s", *s.Effect)
	case s.Live != nil && *s.Live:
		t.Field("Effect", "a live script")
	default:
		t.Field("Effect", "none")
	}
	if s.Error != nil {
		t.Field("Error", "%s", *s.Error)
	}
	if s.LiveError != "" {
		t.Field("Live script", "%s", s.LiveError)
	}
	if len(s.Params) == 0 {
		return
	}
	t.Line("")
	t.Table("Parameter", "Value")
	for _, field := range s.Params {
		t.Row(field.Name, showValue(field.Value))
	}
}

// A param is KEY=VALUE as the user gave it.
type param struct{ key, text string }

func splitParams(args []string) ([]param, error) {
	params := make([]param, len(args))
	seen := map[string]bool{}
	for i, arg := range args {
		key, text, found := strings.Cut(arg, "=")
		if !found || key == "" {
			return nil, output.Usage("-p %s: must be KEY=VALUE", arg)
		}
		if seen[key] {
			return nil, output.Usage("-p %s is given twice", key)
		}
		seen[key] = true
		params[i] = param{key, text}
	}
	return params, nil
}

func paramError(code, key, format string, args ...any) *output.Error {
	e := output.Usage(format, args...)
	key = "params." + key // as in the errors of the device
	e.Code, e.Key = code, &key
	return e
}

// typeParams adds the given values to params, as the schema of the effect says.
func typeParams(effect string, schema api.ParamSchemas, params api.Object, given []param) (api.Object, error) {
	seen := map[string]bool{}
	for _, p := range given {
		found := schema.Find(p.key)
		if found == nil {
			var keys []string
			for _, known := range schema {
				keys = append(keys, known.Key)
			}
			e := paramError("unknown_key", p.key, "unknown parameter. %s has: %s", effect, strings.Join(keys, ", "))
			e.Hint = "See: lumicore effect show " + effect
			return nil, e
		}
		if seen[found.Key] {
			return nil, paramError("duplicate_key", p.key, "sets %s a second time", found.Key)
		}
		seen[found.Key] = true
		value, err := typeValue(*found, p.text)
		if err != nil {
			return nil, paramError("invalid_type", p.key, "%s", err)
		}
		params.Set(found.Key, value)
	}
	return params, nil
}

// typeValue turns text into JSON of the type in the schema. It does not check limits and names: the
// device does.
func typeValue(schema api.ParamSchema, text string) (json.RawMessage, error) {
	switch {
	case schema.Const != nil:
		if text != showValue(schema.Const) {
			return nil, fmt.Errorf("must be %s", showValue(schema.Const))
		}
		return schema.Const, nil
	case schema.Type == "integer":
		if _, ok := number(text); ok && isWhole(text) {
			return json.RawMessage(text), nil
		}
		return nil, errors.New("must be an integer")
	case schema.Type == "number":
		if _, ok := number(text); ok {
			return json.RawMessage(text), nil
		}
		return nil, errors.New("must be a number")
	case schema.Type == "boolean":
		if text != "true" && text != "false" {
			return nil, errors.New("must be true or false")
		}
		return json.RawMessage(text), nil
	case schema.Type == "string":
		return quote(text), nil
	case schema.Type == "array" && schema.Items != nil:
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(text, "["), "]"), ",")
		if n := schema.MinItems; n == schema.MaxItems && n > 0 && len(parts) != n {
			return nil, fmt.Errorf("must be %d values with commas, such as %s", n, showValue(schema.Default))
		}
		values := make([]json.RawMessage, len(parts))
		for i, part := range parts {
			value, err := typeValue(*schema.Items, strings.TrimSpace(part))
			if err != nil {
				return nil, fmt.Errorf("value %d %w", i+1, err)
			}
			values[i] = value
		}
		return json.Marshal(values)
	}
	return guessValue(text), nil // a type that came later than this program
}

// number reads a number as JSON has it: no hex, no "inf".
func number(text string) (float64, bool) {
	var n float64
	err := json.Unmarshal([]byte(text), &n)
	return n, err == nil && text != "null" && strings.TrimSpace(text) == text
}

// isWhole tells whether a JSON number is an integer, such as 30, 30.0 and 3e1. A float64 would round
// 30.0000000000000001 to one.
func isWhole(number string) bool {
	digits, exponent, _ := strings.Cut(strings.ToLower(strings.TrimPrefix(number, "-")), "e")
	whole, fraction, _ := strings.Cut(digits, ".")
	digits = whole + fraction
	significant := strings.TrimRight(digits, "0")
	if significant == "" || exponent == "" && len(significant) <= len(whole) {
		return true
	}
	shift, err := strconv.Atoi(cmp.Or(exponent, "0"))
	if err != nil {
		return !strings.HasPrefix(exponent, "-") // far too large, or far too small
	}
	return len(whole)+shift >= len(significant)
}

func quote(text string) json.RawMessage {
	value, _ := json.Marshal(text) // cannot fail
	return value
}

// guessParams is for a live script, whose schema the device does not tell. now are its values.
func guessParams(now api.Object, given []param) api.Object {
	var params api.Object
	for _, p := range given {
		value := guessValue(p.text)
		if old := now.Get(p.key); old != nil && old[0] == '"' {
			value = quote(p.text) // the name of an option can look like a number
		}
		params.Set(p.key, value)
	}
	return params
}

// guessValue takes JSON as it is, 1,2 as a list, and everything else as text.
func guessValue(text string) json.RawMessage {
	if json.Valid([]byte(text)) {
		return json.RawMessage(text)
	}
	list := "[" + text + "]"
	if strings.Contains(text, ",") && json.Valid([]byte(list)) {
		return json.RawMessage(list)
	}
	return quote(text)
}
