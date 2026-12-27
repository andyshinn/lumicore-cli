package cli

import (
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// PresetCmd is the noun "preset".
type PresetCmd struct {
	List   PresetListCmd   `cmd:"" aliases:"ls" help:"List the presets."`
	Save   PresetSaveCmd   `cmd:"" aliases:"s" help:"Save the effect that is selected now, with its parameters."`
	Apply  PresetApplyCmd  `cmd:"" aliases:"a" help:"Show a preset."`
	Rename PresetRenameCmd `cmd:"" aliases:"r" help:"Rename a preset."`
	Delete PresetDeleteCmd `cmd:"" aliases:"del" help:"Delete a preset. The light does not change."`
}

const presetHint = "See: lumicore preset list"

type presetEntry = api.Result[api.Preset]

// PresetListCmd is "preset list".
type PresetListCmd struct{}

// Run lists the presets.
func (*PresetListCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	raw, presets, err := client.Presets(app.Ctx)
	if err != nil {
		return err
	}
	return app.Out.Result(raw, func(t *output.Text) {
		if len(presets) == 0 {
			t.Line("There are no presets. Save what is selected now with: lumicore preset save <name>")
			return
		}
		// The device has no order.
		slices.SortFunc(presets, func(a, b presetEntry) int { return strings.Compare(a.Value.Name, b.Value.Name) })
		t.Table("Preset", "Effect", "Transition")
		for _, preset := range presets {
			t.Row(preset.Value.Name, presetEffects(preset.Value), presetTime(preset.Value))
		}
	})
}

func presetEffects(p api.Preset) string {
	if p.Segments == nil {
		return "damaged"
	}
	var effects []string
	for _, segment := range *p.Segments {
		effects = append(effects, segment.Effect)
	}
	return strings.Join(effects, ", ")
}

func presetTime(p api.Preset) string {
	if p.TransitionMS == nil {
		return "default"
	}
	return strconv.Itoa(*p.TransitionMS) + " ms"
}

// Names of new presets are sent as NFC, so that the same ä from two systems is one name. Presets of
// other programs can have other names, and those are found too.
func presetName(name string) string { return norm.NFC.String(name) }

// findPreset looks for exactly this name first, then for one that looks the same.
func findPreset(presets []presetEntry, name string) *presetEntry {
	matches := []func(string) bool{
		func(other string) bool { return other == name },
		func(other string) bool { return other == presetName(name) },
		func(other string) bool { return presetName(other) == presetName(name) },
	}
	for _, match := range matches {
		if i := slices.IndexFunc(presets, func(p presetEntry) bool { return match(p.Value.Name) }); i >= 0 {
			return &presets[i]
		}
	}
	return nil
}

// withPreset calls do with the name of a preset as the device has it. It only reads the list if the
// name could be a different one.
func withPreset(app *App, client *api.Client, name string, do func(name string) error) error {
	var err error
	if name == presetName(name) {
		if err = do(name); !isNotFound(err) {
			return err
		}
	}
	_, presets, listErr := client.Presets(app.Ctx)
	if listErr != nil {
		return listErr
	}
	if found := findPreset(presets, name); found != nil && (err == nil || found.Value.Name != name) {
		err = do(found.Value.Name)
	} else if err == nil {
		err = do(presetName(name))
	}
	return notFound(err, presetHint, "there is no preset %s", name)
}

// PresetSaveCmd is "preset save".
type PresetSaveCmd struct {
	Name string `arg:"" help:"Name of the preset, up to 32 bytes."`

	TransitionMS *int `name:"transition-ms" help:"Transition time that is saved with the preset." placeholder:"MS"`
}

// Run saves the preset.
func (c *PresetSaveCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	name := presetName(c.Name)
	if !app.Yes {
		_, presets, err := client.Presets(app.Ctx)
		if err != nil {
			return err
		}
		if err := confirmReplace(app, presets, name); err != nil {
			return err
		}
	}
	preset, err := client.SavePreset(app.Ctx, name, c.TransitionMS)
	if err != nil {
		return err
	}
	return app.Out.Result(preset.Raw, func(t *output.Text) {
		t.Line("Saved %s: %s", preset.Value.Name, presetEffects(preset.Value))
	})
}

func confirmReplace(app *App, presets []presetEntry, name string) error {
	if !slices.ContainsFunc(presets, func(p presetEntry) bool { return p.Value.Name == name }) {
		return nil
	}
	return app.Confirm("Replace the preset %s?", name)
}

// PresetApplyCmd is "preset apply".
type PresetApplyCmd struct {
	Name string `arg:"" help:"Name of the preset."`

	TransitionMS *int `name:"transition-ms" help:"Transition time for this change only." placeholder:"MS"`
}

// Run shows the preset.
func (c *PresetApplyCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	var result api.Result[api.Segments]
	err = withPreset(app, client, c.Name, func(name string) (err error) {
		result, err = client.ApplyPreset(app.Ctx, name, c.TransitionMS)
		return err
	})
	if err != nil {
		return err
	}
	return app.Out.Result(result.Raw, func(t *output.Text) {
		for i, segment := range result.Value.Segments {
			if i > 0 {
				t.Line("")
			}
			if len(result.Value.Segments) > 1 {
				t.Field("Segment", "%d", i)
			}
			showSegment(t, segment)
		}
	})
}

// PresetRenameCmd is "preset rename".
type PresetRenameCmd struct {
	Old string `arg:"" help:"Name of the preset."`
	New string `arg:"" help:"Its new name, up to 32 bytes."`
}

// Run renames the preset. The device cannot do it in one step: it is stored under the new name, and
// only when that has worked is the old one deleted.
func (c *PresetRenameCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	_, presets, err := client.Presets(app.Ctx)
	if err != nil {
		return err
	}
	old := findPreset(presets, c.Old)
	if old == nil {
		return &output.Error{
			Exit: output.ExitRefused, Code: "not_found", Message: "there is no preset " + c.Old, Hint: presetHint,
		}
	}
	oldName, newName := old.Value.Name, presetName(c.New)
	if oldName == newName {
		return output.Usage("the preset has the name %s already", newName)
	}
	if old.Value.Segments == nil {
		return &output.Error{
			Exit: output.ExitRefused, Code: "preset_damaged",
			Message: "the preset " + oldName + " is damaged, so it cannot be renamed. Save it again or delete it",
		}
	}
	if err := confirmReplace(app, presets, newName); err != nil {
		return err
	}
	renamed, err := client.CopyPreset(app.Ctx, *old, newName)
	if err != nil {
		e := explain(err)
		switch e.Code {
		case "storage_full":
			e.Hint = "Renaming needs room for one more preset for a moment. Nothing was changed."
		case "bad_answer":
			e.Hint = oldName + " was not deleted. See: lumicore preset list"
		}
		return e
	}
	if err := client.DeletePreset(app.Ctx, oldName); err != nil && !isNotFound(err) {
		e := explain(err)
		e.Message = "stored as " + newName + ", but " + oldName + " could not be deleted: " + e.Message
		e.Hint = "Delete it with: lumicore preset delete"
		return e
	}
	return app.Out.Result(renamed.Raw, func(t *output.Text) { t.Line("Renamed %s to %s", oldName, newName) })
}

// PresetDeleteCmd is "preset delete".
type PresetDeleteCmd struct {
	Name string `arg:"" help:"Name of the preset."`
}

// Run deletes the preset.
func (c *PresetDeleteCmd) Run(app *App) error {
	client, err := app.Client()
	if err != nil {
		return err
	}
	if err := app.Confirm("Delete the preset %s from the device?", c.Name); err != nil {
		return err
	}
	deleted := c.Name
	err = withPreset(app, client, c.Name, func(name string) error {
		deleted = name
		return client.DeletePreset(app.Ctx, name)
	})
	if err != nil {
		return err
	}
	return app.Out.Result(map[string]string{"deleted": deleted}, func(t *output.Text) {
		t.Line("Deleted the preset %s", deleted)
	})
}
