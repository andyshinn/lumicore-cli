package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// PaletteCmd is the noun "palette".
type PaletteCmd struct {
	List   PaletteListCmd   `cmd:"" help:"List the palettes."`
	Show   PaletteShowCmd   `cmd:"" help:"Show the colors of a palette."`
	Push   PalettePushCmd   `cmd:"" help:"Store a palette on the device."`
	Pull   PalettePullCmd   `cmd:"" help:"Download a palette as the JSON that push takes."`
	Delete PaletteDeleteCmd `cmd:"" help:"Delete a palette from the device."`
}

const paletteHint = "See: lumicore palette list"

// PaletteListCmd is "palette list".
type PaletteListCmd struct{}

// Run lists the palettes.
func (*PaletteListCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	list, err := client.Palettes(app.Ctx)
	if err != nil {
		return err
	}
	return app.Out.Result(list.Raw, func(t *output.Text) {
		t.Table("Palette", "Name", "Stops", "Origin")
		for _, palette := range list.Value.Palettes {
			t.Row(palette.Slug, palette.Name, strconv.Itoa(len(palette.Stops)), origin(palette.Builtin))
		}
	})
}

// PaletteShowCmd is "palette show".
type PaletteShowCmd struct {
	Slug string `arg:"" help:"Name of the palette, as in the list."`
}

// Run shows a palette.
func (c *PaletteShowCmd) Run(app *App) error {
	palette, err := readPalette(app, c.Slug)
	if err != nil {
		return err
	}
	return app.Out.Result(palette.Raw, func(t *output.Text) {
		p := palette.Value
		t.Field("Palette", "%s, %s", p.Slug, origin(p.Builtin))
		t.Field("Name", "%s", p.Name)
		t.Line("")
		t.Table("At", "Color")
		for _, stop := range p.Stops {
			t.Row(strconv.Itoa(stop.At), stop.Color)
		}
	})
}

func readPalette(app *App, slug string) (api.Result[api.Palette], error) {
	client, err := app.Client()
	if err != nil {
		return api.Result[api.Palette]{}, err
	}
	palette, err := client.Palette(app.Ctx, slug)
	return palette, notFound(err, paletteHint, "there is no palette %s", slug)
}

// PalettePushCmd is "palette push".
type PalettePushCmd struct {
	File string `arg:"" help:"JSON file with name and stops, as pull writes it. - for stdin."`
	Slug string `help:"Name of the palette on the device, if not that of the file." placeholder:"NAME"`
}

// The device has the limit for palettes, far below this. This one is for a wrong file.
const maxPaletteFile = 64 << 10

// Run stores the palette.
func (c *PalettePushCmd) Run(app *App) error {
	slug := c.Slug
	if slug == "" {
		if c.File == "-" {
			return output.Usage("a palette from stdin needs --slug")
		}
		slug = strings.TrimSuffix(filepath.Base(c.File), ".json")
	}
	if c.File == "-" && app.TokenFile == "-" {
		return output.Usage("only one of the palette and --token-file can come from stdin")
	}
	client, err := app.Client()
	if err != nil {
		return err
	}
	text, err := c.read(app)
	if err != nil {
		return err
	}
	palette, err := client.PutPalette(app.Ctx, slug, text)
	if err != nil {
		return c.explain(err, slug)
	}
	return app.Out.Result(palette.Raw, func(t *output.Text) {
		t.Line("Stored %s: %s", palette.Value.Slug, palette.Value.Name)
	})
}

// read returns the file without spaces, because the device counts them too.
func (c *PalettePushCmd) read(app *App) (json.RawMessage, error) {
	in := app.env.Streams.In
	if c.File != "-" {
		file, err := os.Open(c.File)
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		in = file
	}
	text, err := io.ReadAll(io.LimitReader(in, maxPaletteFile+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read the palette: %w", err)
	}
	if len(text) > maxPaletteFile {
		return nil, output.Usage("%s is too large for a palette", c.File)
	}
	text = bytes.TrimPrefix(text, []byte("\ufeff")) // some editors on Windows
	var compact bytes.Buffer
	if err := json.Compact(&compact, text); err != nil {
		e := &output.Error{Exit: output.ExitError, Code: "invalid_json", Message: fmt.Sprintf("%s is not JSON: %v", c.File, err)}
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			e.Line = 1 + bytes.Count(text[:min(int(syntax.Offset), len(text))], []byte("\n"))
			e.Message = fmt.Sprintf("%s:%d: not JSON: %v", c.File, e.Line, err)
		}
		return nil, e
	}
	return compact.Bytes(), nil
}

func (*PalettePushCmd) explain(err error, slug string) error {
	var refused *api.Error
	if errors.As(err, &refused) && (refused.Code == "builtin" || refused.Code == "invalid_slug") {
		return &output.Error{
			Exit: output.ExitRefused, Code: refused.Code, Message: slug + ": " + refused.Message, Key: refused.Key,
			Hint: "Choose another name with: lumicore palette push --slug",
		}
	}
	return err
}

// PalettePullCmd is "palette pull".
type PalettePullCmd struct {
	Slug string `arg:"" help:"Name of the palette."`
	File string `name:"output" short:"o" help:"Write to this file instead of stdout." placeholder:"FILE"`
}

// Run downloads the palette.
func (c *PalettePullCmd) Run(app *App) error {
	palette, err := readPalette(app, c.Slug)
	if err != nil {
		return err
	}
	text, err := paletteFile(palette.Value)
	if err != nil {
		return err
	}
	if c.File == "" || c.File == "-" {
		return app.Out.Result(json.RawMessage(text), func(t *output.Text) {
			for line := range strings.Lines(string(text)) {
				t.Line("%s", strings.TrimSuffix(line, "\n"))
			}
		})
	}
	if err := savePulled(app, c.File, text); err != nil {
		return err
	}
	result := map[string]string{"slug": c.Slug, "hash": palette.Value.Hash, "file": c.File}
	return app.Out.Result(result, func(t *output.Text) { t.Line("Saved %s to %s", c.Slug, c.File) })
}

// paletteFile is what push takes: the palette without what the device adds.
func paletteFile(p api.Palette) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(struct {
		Name  string            `json:"name"`
		Stops []api.PaletteStop `json:"stops"`
	}{p.Name, p.Stops})
	// Text.Line would escape these in a way that JSON does not have.
	text := out.String()
	out.Reset()
	for _, r := range text {
		if r != '\n' && output.Escape(string(r)) != string(r) {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.Bytes(), err
}

// savePulled writes a file, and asks if there is a different one.
func savePulled(app *App, path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if errors.Is(err, fs.ErrExist) {
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Equal(old, content) {
			return nil
		}
		if err := app.Confirm("Replace the file %s?", path); err != nil {
			return err
		}
		return os.WriteFile(path, content, 0o666)
	}
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Close())
}

// PaletteDeleteCmd is "palette delete".
type PaletteDeleteCmd struct {
	Slug string `arg:"" help:"Name of the palette."`
}

// Run deletes the palette.
func (c *PaletteDeleteCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	if err := app.Confirm("Delete the palette %s from the device?", c.Slug); err != nil {
		return err
	}
	if err := client.DeletePalette(app.Ctx, c.Slug); err != nil {
		return notFound(err, paletteHint, "there is no palette %s", c.Slug)
	}
	return app.Out.Result(map[string]string{"deleted": c.Slug}, func(t *output.Text) {
		t.Line("Deleted the palette %s", c.Slug)
	})
}
