package cli

import (
	"github.com/alecthomas/kong"

	"github.com/andyshinn/lumicore-cli/internal/output"
)

// Stub is a command that is not built yet. It is not in the help of the commands above it, and says so
// when it is called. To build the command, replace the Stub in its struct with the real fields.
type Stub struct {
	Args []string `arg:"" optional:"" passthrough:"" hidden:""`
}

func (Stub) stub() {}

const notBuilt = "Not built yet: this version cannot do it."

// checkBuilt fails for them, so that no script takes a call for a success.
func checkBuilt(selected *kong.Node) error {
	if selected.Help != notBuilt {
		return nil
	}
	e := output.Usage("%s is not built yet in this version", commandPath(selected))
	e.Code = "not_built"
	return e
}

// hideStubs hides them, and each noun of which nothing is built.
func hideStubs(app *kong.Kong) error {
	hideStubsBelow(app.Model.Node)
	return nil
}

func hideStubsBelow(node *kong.Node) (built bool) {
	if node.Target.IsValid() && node.Target.CanAddr() {
		if _, stub := node.Target.Addr().Interface().(interface{ stub() }); stub {
			node.Hidden, node.Help = true, notBuilt
			return false
		}
	}
	built = node.Leaf()
	for _, child := range node.Children {
		if hideStubsBelow(child) {
			built = true
		}
	}
	if !built {
		node.Hidden, node.Help = true, notBuilt
	}
	return built
}
