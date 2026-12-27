package cli

import (
	"errors"
	"slices"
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
			e := output.Usage("%s has no command %q", commandPath(node), word)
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
	return "See: " + commandPath(node) + " --help"
}

// findCommand finds stubs too, unlike findChild.
func findCommand(node *kong.Node, name string) *kong.Node {
	for _, child := range node.Children {
		if isNamed(child, name) {
			return child
		}
	}
	return nil
}

func isNamed(node *kong.Node, name string) bool {
	return node.Name == name || slices.Contains(node.Aliases, name)
}

// commandPath is Kong's FullPath without the aliases, so that it can be typed.
func commandPath(node *kong.Node) string {
	names := []string{node.Name}
	for node = node.Parent; node != nil; node = node.Parent {
		names = append(names, node.Name)
	}
	slices.Reverse(names)
	return strings.Join(names, " ")
}

// printHelp shows aliases only in the list of commands, and there only for the last word. Kong would also
// write "lumicore device (d) info (i)". The arguments are parsed already, so they are not needed any more.
func printHelp(options kong.HelpOptions, parsed *kong.Context) error {
	for node := selectedNode(parsed); node != nil; node = node.Parent {
		node.Aliases = nil
	}
	return kong.DefaultHelpPrinter(options, parsed)
}
