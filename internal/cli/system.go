package cli

import (
	"context"
	"os"
	"runtime"
	"runtime/debug"

	"golang.org/x/term"

	"github.com/andyshinn/lumicore-cli/internal/discover"
	"github.com/andyshinn/lumicore-cli/internal/flash"
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/serial"
)

// System is the Env of the real program. version is empty if this is not a release.
func System(version string) Env {
	if version == "" {
		version = "dev"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version // go install, or the commit
		}
	}
	return Env{
		Version: version,
		Getenv:  os.Getenv,
		USB:     USB{Ports: serial.Ports, Open: serial.Open, Flash: flash.Library},
		OS:      runtime.GOOS,
		Browse:  discover.Browse,
		Streams: output.Streams{
			In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
			InTerminal:  isTerminal(os.Stdin),
			OutTerminal: isTerminal(os.Stdout),
			ErrTerminal: isTerminal(os.Stderr),
			NoColor: os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" ||
				!output.EnableColor(os.Stdout, os.Stderr),
			ReadSecret: readSecret,
		},
	}
}

func isTerminal(file *os.File) bool { return term.IsTerminal(int(file.Fd())) }

func readSecret(ctx context.Context) (string, error) {
	fd := int(os.Stdin.Fd())
	before, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	type result struct {
		text []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := term.ReadPassword(fd)
		done <- result{text, err}
	}()
	select {
	case <-ctx.Done():
		_ = term.Restore(fd, before) // or the shell would not show what is typed
		return "", ctx.Err()
	case r := <-done:
		return string(r.text), r.err
	}
}
