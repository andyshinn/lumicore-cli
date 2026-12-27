// Command lumicore controls Lumicore LED controllers.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/andyshinn/lumicore-cli/internal/cli"
)

// Set by the release build with -ldflags "-X main.version=...". See .goreleaser.yaml.
var version, commit, date string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C ends the program at once
	os.Exit(cli.Main(ctx, os.Args[1:], cli.System(cli.Build{Version: version, Commit: commit, Date: date})))
}
