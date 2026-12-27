package cli

import (
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestComplete(t *testing.T) {
	for line, want := range map[string]string{
		// The words before the cursor, and what is proposed, without the descriptions.
		"sta":                             "state",
		"state ":                          "get set",
		"--host 192.0.2.1 --json state g": "get",
		"--host=192.0.2.1 state g":        "get",
		"--host state ":                   "state segment effect palette preset relay config device profile version completion",
		"state set --p":                   "--profile --power",
		"state set --power ":              "on off",
		"state set --power=o":             "--power=on --power=off",
		"state set --power=on --int":      "--interrupt",
		"state set --interrupt b":         "blend",
		"state set --dither ":             "fades always off fixed",
		"state set --brightness ":         "",
		"state set --json=":               "",
		"state set --nope=":               "",
		"state set --power on ":           "",
		"--host ":                         "",
		"relay set ":                      "",
		"relay set 1 ":                    "on off",
		"relay set 1 on ":                 "",
		"effect timing fire2 ":            "default",
		"effect push ":                    ":files",
		"effect push a.lua ":              "",
		"effect push -- ":                 ":files",
		"effect pull fire2 -o ":           ":files",
		"effect pull fire2 --output=x":    ":files",
		"state get --token-file ":         ":files",
		"segment set 0 -p speed=1 --ef":   "--effect",
		"usb setup --skip ":               "flash wifi profile leds",
		"usb setup --clock":               "--clock-pin",
		"usb flash --dir ":                ":files",
		"completion ":                     "bash zsh fish powershell",
		"help ":                           "state segment effect palette preset relay config device usb profile version completion",
		"help usb s":                      "setup",
		"help usb setup ":                 "",
		"help completion ":                "",
		"help usb setup --sk":             "",
		"help --js":                       "--json",
		"d ":                              "info discover restart update",
		"st s --p":                        "--profile --power",
		"help u s":                        "setup",
		"hel":                             "help",
		"nope ":                           "state segment effect palette preset relay config device profile version completion",
	} {
		words := strings.Split(line, " ")
		words[len(words)-1] = "+" + words[len(words)-1]
		var got []string
		for proposal := range strings.Lines(newSession(t).must(append([]string{completeCommand}, words...)...).out) {
			word, _, _ := strings.Cut(strings.TrimSuffix(proposal, "\n"), "\t")
			got = append(got, word)
		}
		wanted := strings.Fields(want)
		if strings.Contains(want, "state segment") { // all nouns, also those that are not in this list
			for _, noun := range wanted {
				if !slices.Contains(got, noun) {
					t.Errorf("%q: %s is missing in %q", line, noun, got)
				}
			}
			continue
		}
		slices.Sort(got)
		slices.Sort(wanted)
		if !slices.Equal(got, wanted) {
			t.Errorf("%q: got %q, want %q", line, got, wanted)
		}
	}
}

// Nobody should be led to a command that is not there.
func TestCompleteHidesStubs(t *testing.T) {
	_, stubs := commands(t)
	for _, stub := range stubs {
		name, _, _ := strings.Cut(stub, " [")
		words := strings.Fields(name)
		words[len(words)-1] = "+" + words[len(words)-1]
		if out := newSession(t).must(append([]string{completeCommand}, words...)...).out; out != "" {
			t.Errorf("%s: %q", name, out)
		}
	}
}

func TestCompletionScripts(t *testing.T) {
	check := map[string][]string{"bash": {"bash", "-n"}, "zsh": {"zsh", "-n"}, "fish": {"fish", "--no-execute"}}
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		s := newSession(t)
		script := s.must("completion", shell).out
		s.env["LUMICORE_JSON"] = "1" // must not change what the start file of a shell gets
		if s.must("completion", shell).out != script || s.must("completion", shell, "--json").out != script {
			t.Errorf("%s: another script with JSON", shell)
		}
		if !strings.Contains(script, "lumicore "+completeCommand) {
			t.Errorf("%s: got %s", shell, script)
		}
		if check[shell] == nil || runtime.GOOS == "windows" { // where bash can be one that needs WSL
			continue
		}
		if _, err := exec.LookPath(check[shell][0]); err != nil {
			continue
		}
		command := exec.Command(check[shell][0], check[shell][1:]...)
		command.Stdin = strings.NewReader(script)
		if out, err := command.CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", shell, err, out)
		}
	}
	newSession(t).fails(2, "usage", "completion", "tcsh")
	newSession(t).fails(2, "usage", "completion")
}
