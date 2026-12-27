package apitest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

const maxStored = 32 // palettes, and presets

// Palette is one that is on the device.
type Palette struct {
	Slug    string
	Builtin bool
	Name    string
	Stops   []Stop
}

// Stop is a color in a Palette.
type Stop struct {
	At    int    `json:"at"`
	Color string `json:"color"`
}

func newPalettes() []Palette {
	return []Palette{
		{"heat", true, "Heat", []Stop{{0, "#000000"}, {85, "#ff0000"}, {170, "#ffff00"}, {255, "#ffffff"}}},
		{"neon", true, "Neon", []Stop{{0, "#ff006e"}, {70, "#9600ff"}, {140, "#005aff"}, {195, "#00ffc8"}, {255, "#ff006e"}}},
		{"dusk", false, "Dusk & Dawn", []Stop{{0, "#1e005a"}, {255, "#ff9628"}}},
	}
}

func paletteRoutes() []route {
	return []route{
		{method: http.MethodGet, path: "/palettes", handle: listPalettes},
		{method: http.MethodGet, path: "/palettes/*", handle: getPalette},
		{method: http.MethodPut, path: "/palettes/*", limit: 2048, handle: putPalette},
		{method: http.MethodDelete, path: "/palettes/*", handle: deletePalette},
	}
}

func (p Palette) answer() any {
	type content struct {
		Name  string `json:"name"`
		Stops []Stop `json:"stops"`
	}
	c := content{p.Name, p.Stops}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(c)
	hash := sha256.Sum256(bytes.TrimSpace(text.Bytes()))
	return struct {
		Slug    string `json:"slug"`
		Builtin bool   `json:"builtin"`
		Hash    string `json:"hash"`
		content
	}{p.Slug, p.Builtin, hex.EncodeToString(hash[:]), c}
}

func (d *Device) findPalette(slug string) int {
	return slices.IndexFunc(d.Palettes, func(p Palette) bool { return p.Slug == slug })
}

func listPalettes(d *Device, _ Request) response {
	entries := []any{}
	for _, palette := range d.Palettes {
		entries = append(entries, palette.answer())
	}
	return ok(map[string]any{"palettes": entries})
}

func getPalette(d *Device, r Request) response {
	at := d.findPalette(afterPrefix(r, "/palettes/"))
	if at < 0 {
		return failure(http.StatusNotFound, "not_found", "no such palette")
	}
	return ok(d.Palettes[at].answer())
}

func isBuiltin() response {
	return failure(http.StatusConflict, "builtin", "what is built in cannot be replaced or deleted")
}

func invalidSlug() response {
	return failure(http.StatusBadRequest, "invalid_slug",
		"must have 1 to 32 of a-z, 0-9, _ and -, and start with a letter or digit")
}

func putPalette(d *Device, r Request) response {
	palette := Palette{Slug: afterPrefix(r, "/palettes/")}
	fields, bad := parseObject(r.Body)
	if bad != nil {
		return *bad
	}
	if bad := palette.read(fields); bad != nil {
		return *bad
	}
	if !slugs.MatchString(palette.Slug) {
		return invalidSlug()
	}
	at := d.findPalette(palette.Slug)
	switch {
	case at >= 0 && d.Palettes[at].Builtin:
		return isBuiltin()
	case at >= 0:
		d.Palettes[at] = palette
		return ok(palette.answer())
	}
	stored := 0
	for _, p := range d.Palettes {
		if !p.Builtin {
			stored++
		}
	}
	if stored == maxStored {
		return failure(http.StatusInsufficientStorage, "storage_full", "there are 32 palettes already, delete one")
	}
	d.Palettes = append(d.Palettes, palette)
	return response{status: http.StatusCreated, body: palette.answer()}
}

// read is read_palette() in palette_json.cpp.
func (p *Palette) read(fields []field) *response {
	wrong := func(code, message, key string) *response {
		return refuse(keyFailure(http.StatusBadRequest, code, message, key))
	}
	var name *string
	var stops []json.RawMessage
	for _, f := range fields {
		switch f.name {
		case "name":
			_ = json.Unmarshal(f.value, &name)
		case "stops":
			_ = json.Unmarshal(f.value, &stops)
		default:
			return wrong("unknown_key", "is not known", f.name)
		}
	}
	switch {
	case name == nil:
		return wrong("invalid_type", "must be a string", "name")
	case *name == "" || len(*name) > 32 || strings.Contains(*name, "\x00"):
		return wrong("invalid_value", "must have 1 to 32 bytes, without NUL", "name")
	case stops == nil:
		return wrong("invalid_type", "must be a list of stops", "stops")
	}
	p.Name = *name
	for i, text := range stops {
		key := fmt.Sprintf("stops[%d]", i)
		if i == 16 {
			return wrong("out_of_range", "must have 2 to 16 stops", "stops")
		}
		if text[0] != '{' {
			return wrong("invalid_type", "must be an object", key)
		}
		var at *float64
		var color *string
		for _, f := range fieldsOf(text, key+".") {
			switch f.name {
			case "at":
				_ = json.Unmarshal(f.value, &at)
			case "color":
				_ = json.Unmarshal(f.value, &color)
			default:
				return wrong("unknown_key", "is not known", f.key)
			}
		}
		switch {
		case at == nil || *at != float64(int(*at)):
			return wrong("invalid_type", "must be an integer", key+".at")
		case *at < 0 || *at > 255:
			return wrong("out_of_range", "must be from 0 to 255", key+".at")
		case color == nil || len(*color) != 7 || !colors.MatchString(*color):
			return wrong("invalid_type", `must be a color such as "#ff8000"`, key+".color")
		}
		p.Stops = append(p.Stops, Stop{int(*at), strings.ToLower(*color)})
	}
	last := len(p.Stops) - 1
	if last < 1 {
		return wrong("out_of_range", "must have 2 to 16 stops", "stops")
	}
	if p.Stops[0].At != 0 {
		return wrong("out_of_range", "must be 0 in the first stop", "stops[0].at")
	}
	for i := 1; i <= last; i++ {
		if p.Stops[i].At < p.Stops[i-1].At {
			return wrong("out_of_range", "must not be less than in the stop before", fmt.Sprintf("stops[%d].at", i))
		}
	}
	if p.Stops[last].At != 255 {
		return wrong("out_of_range", "must be 255 in the last stop", fmt.Sprintf("stops[%d].at", last))
	}
	return nil
}

func deletePalette(d *Device, r Request) response {
	at := d.findPalette(afterPrefix(r, "/palettes/"))
	switch {
	case at < 0:
		return noFile()
	case d.Palettes[at].Builtin:
		return isBuiltin()
	}
	d.Palettes = slices.Delete(d.Palettes, at, at+1)
	return noContent()
}
