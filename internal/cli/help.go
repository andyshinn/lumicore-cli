package cli

import (
	"errors"
	"strings"

	"github.com/alecthomas/kong"

	"github.com/andyshinn/lumicore-cli/internal/output"
)

// HelpCmd is "help": the same as --help after the command.
type HelpCmd struct {
	Command []string `arg:"" optional:"" help:"The command, such as usb or usb setup."`
}

// Run writes the help.
func (c *HelpCmd) Run(parsed *kong.Context) error {
	node := parsed.Model.Node
	for _, word := range c.Command {
		child := findCommand(node, word)
		if child == nil {
			e := output.Usage("%s has no command %q", node.FullPath(), word)
			e.Hint = seeHelp(node)
			return e
		}
		node = child
	}
	if node.Parent != nil {
		if err := checkBuilt(node); err != nil {
			return err
		}
	}
	command, err := kong.Trace(parsed.Kong, c.Command)
	if err != nil {
		return err
	}
	return command.PrintUsage(false)
}

// needsCommand tells if the arguments are right but end before a verb, as in "lumicore usb".
func needsCommand(err error) (parsed *kong.Context, ok bool) {
	var e *kong.ParseError
	if !errors.As(err, &e) || e.Context == nil || e.Context.Error != nil {
		return nil, false
	}
	return e.Context, len(selectedNode(e.Context).Children) > 0
}

// selectedNode is the command that was given, or the program if there is none.
func selectedNode(parsed *kong.Context) *kong.Node {
	if node := parsed.Selected(); node != nil {
		return node
	}
	return parsed.Model.Node
}

func seeHelp(node *kong.Node) string {
	return "See: " + strings.TrimSpace(node.FullPath()) + " --help"
}

// findCommand finds stubs too, unlike findChild.
func findCommand(node *kong.Node, name string) *kong.Node {
	for _, child := range node.Children {
		if child.Name == name {
			return child
		}
	}
	return nil
}
