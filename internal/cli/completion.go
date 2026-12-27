package cli

import (
	"embed"
	"reflect"
	"slices"
	"strings"

	"github.com/alecthomas/kong"
)

//go:embed completions
var completionScripts embed.FS

// CompletionCmd is "completion".
type CompletionCmd struct {
	Shell string `arg:"" help:"bash, zsh, fish or powershell." enum:"bash,zsh,fish,powershell"`
}

// Help says how to use it.
func (CompletionCmd) Help() string {
	return `The packages and the Homebrew cask install the completion. Otherwise add a line to the start file of the shell:

  bash        eval "$(lumicore completion bash)"
  zsh         eval "$(lumicore completion zsh)"    # after compinit
  fish        lumicore completion fish | source
  powershell  lumicore completion powershell | Out-String | Invoke-Expression`
}

// Run writes the script for the shell.
func (c *CompletionCmd) Run(app *App) error {
	script, err := completionScripts.ReadFile("completions/lumicore." + c.Shell)
	if err != nil {
		return err
	}
	return app.Out.Shell(string(script))
}

// completeCommand is what the scripts call at each completion, with the words after "lumicore" up to the
// cursor. The last one, which may be empty, has a + before it, because old versions of PowerShell leave out
// empty arguments. The answer has a line for each proposal: the word, a tab and a description. The
// line completeFiles asks the shell for the names of files.
//
// It reads no file and asks no device, so it is fast and has no side effects.
const (
	completeCommand = "__complete"
	completeFiles   = ":files"
)

func complete(root *kong.Node, words []string) []string {
	last := len(words) - 1
	current, ok := strings.CutPrefix(words[last], "+")
	if !ok {
		return nil
	}
	node, options, positional := root, true, 0
	help := false // after "help", which takes the names of commands

	owner := func() *kong.Node { // of the options
		if help {
			return root
		}
		return node
	}
	var waiting *kong.Flag // for its value
	for _, word := range words[:last] {
		switch {
		case waiting != nil:
			waiting = nil
		case options && word == "--":
			options = false
		case options && len(word) > 1 && word[0] == '-':
			if flag, _, hasValue := findFlag(owner(), word); flag != nil && !hasValue && !flag.IsBool() {
				waiting = flag
			}
		default:
			if child := findChild(node, word); child != nil && !help && child.Target.Type() == reflect.TypeFor[HelpCmd]() {
				help = true
			} else if child != nil {
				node = child
			} else {
				positional++
			}
		}
	}

	if waiting != nil {
		return completeValue(waiting.Value, waiting.PlaceHolder, "", current)
	}
	if options && strings.HasPrefix(current, "-") {
		if flag, value, hasValue := findFlag(owner(), current); hasValue {
			if flag == nil || flag.IsBool() {
				return nil
			}
			return completeValue(flag.Value, flag.PlaceHolder, current[:len(current)-len(value)], value)
		}
		var found []string
		for _, flag := range visibleFlags(owner()) {
			found = propose(found, "--"+flag.Name, flag.Help, current)
		}
		return found
	}
	var found []string
	for _, child := range node.Children {
		if !child.Hidden {
			found = propose(found, child.Name, child.Help, current)
		}
	}
	if n := len(node.Positional); n > 0 && !help {
		if positional >= n && node.Positional[n-1].IsCumulative() {
			positional = n - 1
		}
		if positional < n {
			value := node.Positional[positional]
			return append(found, completeValue(value, value.Name, "", current)...)
		}
	}
	return found
}

// completeValue proposes the fixed values: those that Kong checks, or else those of the tag "values",
// which is for values that something else checks. before is what stands before the value in the same word.
func completeValue(value *kong.Value, placeholder, before, current string) []string {
	names := value.Tag.Get("values")
	if value.Enum != "" {
		names = value.Enum
	}
	if names == "" {
		if slices.Contains([]string{"file", "path", "folder"}, strings.ToLower(placeholder)) {
			return []string{completeFiles + "\n"}
		}
		return nil
	}
	var found []string
	for name := range strings.SplitSeq(names, ",") {
		found = propose(found, before+name, "", before+current)
	}
	return found
}

func propose(found []string, word, help, current string) []string {
	if !strings.HasPrefix(word, current) {
		return found
	}
	if help == "" {
		return append(found, word+"\n")
	}
	return append(found, word+"\t"+help+"\n")
}

func findChild(node *kong.Node, name string) *kong.Node {
	for _, child := range node.Children {
		if child.Name == name && !child.Hidden {
			return child
		}
	}
	return nil
}

func visibleFlags(node *kong.Node) []*kong.Flag {
	var flags []*kong.Flag
	for _, group := range node.AllFlags(true) {
		flags = append(flags, group...)
	}
	return flags
}

// findFlag reads --name, --name=value, -n and -nvalue.
func findFlag(node *kong.Node, word string) (flag *kong.Flag, value string, hasValue bool) {
	name, value, hasValue := strings.Cut(word, "=")
	for _, flag := range visibleFlags(node) {
		if name == "--"+flag.Name {
			return flag, value, hasValue
		}
		if short, found := strings.CutPrefix(word, "-"+string(flag.Short)); found && flag.Short != 0 {
			return flag, short, short != ""
		}
	}
	return nil, value, hasValue
}
