package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// EffectPushCmd is "effect push".
type EffectPushCmd struct {
	File string `arg:"" help:"The script."`
	Slug string `help:"Name of the effect on the device, if not that of the file." placeholder:"NAME"`
}

// Run stores the script.
func (c *EffectPushCmd) Run(app *App) error {
	client, err := app.TokenClient()
	if err != nil {
		return err
	}
	source, err := readScript(c.File)
	if err != nil {
		return err
	}
	slug := c.Slug
	if slug == "" {
		slug = slugOf(c.File)
	}
	stored, same, err := pushScript(app.Ctx, client, c.File, slug, source)
	if err != nil {
		return err
	}
	return app.Out.Result(stored.Raw, func(t *output.Text) { printPushed(t, stored.Value, same) })
}

// pushScript stores a script, unless the device has exactly this one. path is for the errors.
func pushScript(ctx context.Context, client *api.Client, path, slug string, source []byte) (stored api.Result[api.Script], same bool, err error) {
	stored, found, err := client.FindScript(ctx, slug)
	if err != nil {
		return stored, false, err
	}
	if found && stored.Value.Hash != nil && *stored.Value.Hash == hashOf(source) {
		return stored, true, nil
	}
	stored, err = client.PutScript(ctx, slug, source)
	return stored, false, scriptError(err, path, slug)
}

func printPushed(t *output.Text, script api.Script, same bool) {
	if same {
		t.Line("%s is on the device already, nothing was sent", script.Slug)
		return
	}
	t.Line("Stored %s: %s", script.Slug, script.Name)
}

// EffectPullCmd is "effect pull".
type EffectPullCmd struct {
	Slug string `arg:"" help:"Name of the effect."`
	File string `name:"output" short:"o" help:"Write to this file instead of stdout." placeholder:"FILE"`
}

// Run downloads the script.
func (c *EffectPullCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	source, err := client.ScriptSource(app.Ctx, c.Slug)
	if err != nil {
		return err
	}
	if c.File != "" && c.File != "-" {
		if err := c.save(app, source); err != nil {
			return err
		}
		return app.Out.Result(pulled{Slug: c.Slug, Hash: hashOf(source), File: c.File}, func(t *output.Text) {
			t.Line("Saved %s to %s", c.Slug, c.File)
		})
	}
	if app.Out.JSON() && !utf8.Valid(source) {
		return &output.Error{
			Exit: output.ExitError, Code: "not_utf8",
			Message: "the script is not UTF-8, so JSON cannot have it. Use --output",
		}
	}
	text := string(source)
	return app.Out.File(pulled{Slug: c.Slug, Hash: hashOf(source), Source: &text}, source)
}

type pulled struct {
	Slug   string  `json:"slug"`
	Hash   string  `json:"hash"`
	File   string  `json:"file,omitempty"`
	Source *string `json:"source,omitempty"`
}

// save writes the file, and asks if there is a different one.
func (c *EffectPullCmd) save(app *App, source []byte) error {
	file, err := os.OpenFile(c.File, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if errors.Is(err, fs.ErrExist) {
		if info, err := os.Stat(c.File); err == nil && !info.Mode().IsRegular() && !info.IsDir() {
			return os.WriteFile(c.File, source, 0) // such as /dev/null: nothing is lost
		}
		old, err := os.ReadFile(c.File)
		if err != nil {
			return err
		}
		if bytes.Equal(old, source) {
			return nil
		}
		if err := app.Confirm("Replace the file %s?", c.File); err != nil {
			return err
		}
		return replaceFile(c.File, func(w io.Writer) error {
			_, err := w.Write(source)
			return err
		})
	}
	if err != nil {
		return err
	}
	_, err = file.Write(source)
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(c.File) // ours, and only a part
	}
	return err
}

// replaceFile replaces a file only when the new one is complete. It keeps the permissions, and a link.
func replaceFile(path string, write func(io.Writer) error) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	err = write(file)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err == nil {
		err = os.Chmod(file.Name(), info.Mode().Perm())
	}
	if err == nil {
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		_ = os.Remove(file.Name())
	}
	return err
}

// EffectDeleteCmd is "effect delete".
type EffectDeleteCmd struct {
	Slug string `arg:"" help:"Name of the effect."`
}

// Run deletes the script.
func (c *EffectDeleteCmd) Run(app *App) error {
	client, err := app.TokenClient()
	if err != nil {
		return err
	}
	if err := app.Confirm("Delete the effect %s from the device?", c.Slug); err != nil {
		return err
	}
	if err := client.DeleteScript(app.Ctx, c.Slug); err != nil {
		return err
	}
	return app.Out.Result(map[string]string{"deleted": c.Slug}, func(t *output.Text) {
		t.Line("Deleted the effect %s", c.Slug)
	})
}

// The device has the limit for scripts, far below this. This one is for a wrong file.
const maxScriptFile = 64 << 10

func readScript(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	source, err := io.ReadAll(io.LimitReader(file, maxScriptFile+1))
	if err != nil {
		return nil, err
	}
	if len(source) > maxScriptFile {
		return nil, output.Usage("%s is too large for a script", path)
	}
	return source, nil
}

// slugOf is the name of the file without .lua. The device checks it.
func slugOf(path string) string { return strings.TrimSuffix(filepath.Base(path), ".lua") }

func hashOf(source []byte) string {
	sum := sha256.Sum256(source)
	return hex.EncodeToString(sum[:])
}

// scriptError turns what the device says about a script into an error in the file. Other errors stay as they are.
func scriptError(err error, path, slug string) error {
	var refused *api.Error
	if !errors.As(err, &refused) {
		return err
	}
	switch {
	case refused.Code == "script_error" && api.AboutScript(err):
		return located(refused, path, slug)
	case refused.Code == "builtin", refused.Code == "invalid_slug":
		return &output.Error{
			Exit: output.ExitRefused, Code: refused.Code, Message: slug + ": " + refused.Message,
			Key: refused.Key, Hint: "Choose another name with: lumicore effect push --slug",
		}
	}
	return err
}

// located puts the file in the place of slug, the device's name for the script: "dir/fire2.lua:12: message".
func located(refused *api.Error, path, slug string) error {
	e := &output.Error{
		Exit: output.ExitRefused, Code: refused.Code, Message: path + ": " + refused.Message,
		Key: refused.Key, Line: refused.Line, Located: true,
	}
	if rest, found := strings.CutPrefix(refused.Message, slug+":"); found { // mostly followed by the line
		e.Message = path + ":" + rest
		if number, _, more := strings.Cut(rest, ":"); more && e.Line == 0 {
			e.Line, _ = strconv.Atoi(number)
		}
	}
	return e
}
