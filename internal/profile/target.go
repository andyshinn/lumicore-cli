package profile

import (
	"fmt"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
)

// Error is a wrong or missing choice of a device or profile.
type Error struct{ Code, Message, Hint string }

func (e *Error) Error() string { return e.Message }

func (f *File) unknown(name string) error {
	hint := "There are no profiles yet. Add one with: lumicore profile add " + name + " --host <address>"
	if names := f.Names(); len(names) > 0 {
		hint = "Profiles: " + strings.Join(names, ", ")
	}
	return &Error{Code: "unknown_profile", Message: fmt.Sprintf("there is no profile %q", name), Hint: hint}
}

// Choice is what the user gave to choose a device and its token. Empty means not given.
type Choice struct {
	HostFlag    string
	ProfileFlag string
	HostEnv     string
	ProfileEnv  string
	TokenFile   api.Token // what was in the file
	TokenEnv    string
}

// Target is the chosen device.
type Target struct {
	Host    string
	Token   api.Token // empty if there is none
	ID      string    // that the device must have before it gets the token, empty if not known
	Profile string    // empty if the host did not come from one
}

// Choose finds the device and its token in the order of §4. A profile's token and id only count if the
// profile also gave the host: another device must not get them.
func (f *File) Choose(c Choice) (Target, error) {
	if c.HostFlag != "" && c.ProfileFlag != "" {
		return Target{}, &Error{Code: "usage", Message: "--host and --profile cannot be used together"}
	}
	var target Target
	var stored api.Token
	name := ""
	switch {
	case c.HostFlag != "":
		target.Host = c.HostFlag
	case c.ProfileFlag != "":
		name = c.ProfileFlag
	case c.HostEnv != "":
		target.Host = c.HostEnv
	case c.ProfileEnv != "":
		name = c.ProfileEnv
	case f.Default() != "":
		name = f.Default()
	default:
		return Target{}, &Error{
			Code:    "no_host",
			Message: "no device was chosen",
			Hint:    "Use --host or --profile, or set LUMICORE_HOST or LUMICORE_PROFILE, or set a default with: lumicore profile use <name>",
		}
	}
	if name != "" {
		p, found := f.Get(name)
		if !found {
			return Target{}, f.unknown(name)
		}
		target.Host, target.ID, target.Profile, stored = p.Host, p.ID, name, p.Token
	} else {
		host, err := api.ParseHost(target.Host)
		if err != nil {
			return Target{}, &Error{Code: "invalid_host", Message: fmt.Sprintf("%q: %v", target.Host, err)}
		}
		target.Host = host
	}

	switch {
	case c.TokenFile != "":
		target.Token = c.TokenFile
	case c.ProfileFlag != "" && stored != "":
		target.Token = stored
	case c.TokenEnv != "":
		token, err := api.ParseToken(c.TokenEnv)
		if err != nil {
			return Target{}, &Error{Code: "invalid_token", Message: "LUMICORE_TOKEN: " + err.Error()}
		}
		target.Token = token
	default:
		target.Token = stored
	}
	return target, nil
}

// NeedsProfile tells whether the choice depends on the config file.
func (c Choice) NeedsProfile() bool {
	return c.HostFlag == "" && (c.ProfileFlag != "" || c.HostEnv == "")
}
