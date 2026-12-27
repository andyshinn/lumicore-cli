package cli

import (
	"errors"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/profile"
)

// ProfileCmd is the noun "profile".
type ProfileCmd struct {
	List   ProfileListCmd   `cmd:"" aliases:"ls" help:"List the profiles."`
	Add    ProfileAddCmd    `cmd:"" aliases:"a" help:"Add the device at --host, or replace a profile."`
	Use    ProfileUseCmd    `cmd:"" aliases:"u" help:"Make a profile the default."`
	Delete ProfileDeleteCmd `cmd:"" aliases:"del" help:"Delete a profile. The device is not changed."`
}

type profileResult struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	ID       string `json:"id"`
	HasToken bool   `json:"has_token"`
	Default  bool   `json:"default"`
}

func describe(known *profile.File, p profile.Profile) profileResult {
	return profileResult{p.Name, p.Host, p.ID, p.Token != "", p.Name == known.Default()}
}

// sameProfile fails if a profile is not any more what it was when the user was asked. old is empty if it did
// not exist.
func sameProfile(now *profile.File, name string, old profile.Profile) error {
	if p, _ := now.Get(name); p != old {
		return &output.Error{
			Exit: output.ExitError, Code: "profile_changed",
			Message: "another process has changed this profile meanwhile. Nothing was stored",
		}
	}
	return nil
}

// ProfileListCmd is "profile list".
type ProfileListCmd struct{}

// Run lists the profiles. It never shows a token.
func (*ProfileListCmd) Run(app *App) error {
	known, err := app.Profiles()
	if err != nil {
		return err
	}
	list := []profileResult{}
	for _, name := range known.Names() {
		p, _ := known.Get(name)
		list = append(list, describe(known, p))
	}
	return app.Out.Result(map[string]any{"profiles": list}, func(t *output.Text) {
		if len(list) == 0 {
			t.Line("No profiles. Add one with: lumicore profile add <name> --host <address>")
			return
		}
		t.Table("NAME", "HOST", "ID", "TOKEN", "DEFAULT")
		for _, p := range list {
			t.Row(p.Name, p.Host, p.ID, yesNo(p.HasToken), yesNo(p.Default))
		}
	})
}

func yesNo(yes bool) string {
	if yes {
		return "yes"
	}
	return "no"
}

// ProfileAddCmd is "profile add". The device comes from --host only: one from the environment or the
// default profile would be a surprise here, and so would LUMICORE_TOKEN in a file.
type ProfileAddCmd struct {
	Name string `arg:"" help:"Name of the profile."`
}

// Help is shown with --help.
func (*ProfileAddCmd) Help() string {
	return "The token is asked for, or read from --token-file. The device checks it before it is stored. " +
		"Without a token, light control still works."
}

// Run checks the device and the token and stores them.
func (c *ProfileAddCmd) Run(app *App) error {
	if err := profile.CheckName(c.Name); err != nil {
		return err
	}
	if app.Profile != "" {
		return output.Usage("--profile cannot be used here: the name of the new profile is an argument")
	}
	if app.Host == "" {
		return output.Usage("--host is needed: the address of the device")
	}
	host, err := api.ParseHost(app.Host)
	if err != nil {
		return output.Usage("--host: %v", err)
	}
	known, err := app.Profiles()
	if err != nil {
		return err
	}
	old, found := known.Get(c.Name)
	if found {
		if err := app.Confirm("Replace the profile %s of %s and its token?", c.Name, old.Host); err != nil {
			return err
		}
	}

	p := profile.Profile{Name: c.Name, Host: host}
	info, err := app.connect(profile.Target{Host: host}).Info(app.Ctx)
	if err != nil {
		return err
	}
	p.ID = info.Value.ID
	if p.Token, err = c.token(app); err != nil {
		return err
	}
	if p.Token != "" {
		client := app.connect(profile.Target{Host: host, Token: p.Token, ID: p.ID})
		if err := client.CheckToken(app.Ctx); err != nil {
			var refused *api.Error
			if errors.As(err, &refused) && refused.Code == "unauthorized" {
				return &output.Error{
					Exit: output.ExitToken, Code: refused.Code,
					Message: "the device says that this is not its token. Nothing was stored",
				}
			}
			return err
		}
	}
	known, err = app.ChangeProfiles(func(now *profile.File) error {
		if err := sameProfile(now, c.Name, old); err != nil {
			return err
		}
		now.Put(p)
		return nil
	})
	if err != nil {
		return err
	}
	if p.Token == "" {
		app.Out.Note("No token was stored. Commands that need one will not work with this profile.")
	} else {
		app.Out.Note("Note: the device has plain HTTP only. Someone who records your network traffic can read the token when it is used.")
	}
	return app.Out.Result(describe(known, p), func(t *output.Text) {
		t.Line("Added %s: device %s at %s", p.Name, p.ID, p.Host)
		if known.Default() != p.Name {
			t.Line("To make it the default: lumicore profile use %s", p.Name)
		}
	})
}

func (c *ProfileAddCmd) token(app *App) (api.Token, error) {
	if app.TokenFile != "" {
		return app.fileToken()
	}
	if !app.Out.Interactive() {
		return "", nil
	}
	text, err := app.Out.Secret(app.Ctx, "Token of the device, empty for none")
	if text = strings.TrimSpace(text); err != nil || text == "" {
		return "", err
	}
	token, err := api.ParseToken(text)
	if err != nil {
		return "", &output.Error{Exit: output.ExitToken, Code: "invalid_token", Message: err.Error()}
	}
	return token, nil
}

// ProfileUseCmd is "profile use".
type ProfileUseCmd struct {
	Name string `arg:"" help:"Name of the profile."`
}

// Run makes the profile the default.
func (c *ProfileUseCmd) Run(app *App) error {
	known, err := app.ChangeProfiles(func(now *profile.File) error { return now.SetDefault(c.Name) })
	if err != nil {
		return err
	}
	p, _ := known.Get(c.Name)
	return app.Out.Result(describe(known, p), func(t *output.Text) {
		t.Line("%s is the default now: %s", p.Name, p.Host)
	})
}

// ProfileDeleteCmd is "profile delete".
type ProfileDeleteCmd struct {
	Name string `arg:"" help:"Name of the profile."`
}

// Run deletes the profile.
func (c *ProfileDeleteCmd) Run(app *App) error {
	known, err := app.Profiles()
	if err != nil {
		return err
	}
	old, err := known.Find(c.Name)
	if err != nil {
		return err
	}
	if err := app.Confirm("Delete the profile %s and its token?", c.Name); err != nil {
		return err
	}
	wasDefault := false
	_, err = app.ChangeProfiles(func(now *profile.File) error {
		if err := sameProfile(now, c.Name, old); err != nil {
			return err
		}
		wasDefault = now.Default() == c.Name
		return now.Delete(c.Name)
	})
	if err != nil {
		return err
	}
	return app.Out.Result(map[string]string{"deleted": c.Name}, func(t *output.Text) {
		t.Line("Deleted the profile %s", c.Name)
		if wasDefault {
			t.Line("There is no default now")
		}
	})
}
