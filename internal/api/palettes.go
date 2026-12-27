package api

import (
	"context"
	"encoding/json"
	"net/http"
)

// Palettes is the answer of GET /palettes.
type Palettes struct {
	Palettes []Palette `json:"palettes"`
}

// Palette is the answer of GET and PUT /palettes/{slug}.
type Palette struct {
	Slug    string        `json:"slug"`
	Builtin bool          `json:"builtin"`
	Hash    string        `json:"hash"`
	Name    string        `json:"name"`
	Stops   []PaletteStop `json:"stops"`
}

// PaletteStop is a color at a place from 0 to 255.
type PaletteStop struct {
	At    int    `json:"at"`
	Color string `json:"color"`
}

// Palettes lists the palettes.
func (c *Client) Palettes(ctx context.Context) (Result[Palettes], error) {
	return get[Palettes](ctx, c, "/palettes")
}

// Palette reads one palette.
func (c *Client) Palette(ctx context.Context, slug string) (Result[Palette], error) {
	return get[Palette](ctx, c, Path("palettes", slug))
}

// PutPalette stores a palette: an object with its name and stops.
func (c *Client) PutPalette(ctx context.Context, slug string, palette json.RawMessage) (Result[Palette], error) {
	return sendJSON[Palette](ctx, c, http.MethodPut, Path("palettes", slug), palette)
}

// DeletePalette deletes a palette of the user.
func (c *Client) DeletePalette(ctx context.Context, slug string) error {
	_, err := c.Do(ctx, Request{Method: http.MethodDelete, Path: Path("palettes", slug)})
	return err
}
