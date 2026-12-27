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

// Build is what is known about this binary. All fields are empty if it is not a release.
type Build struct {
	Version string
	Commit  string
	Date    string // of the commit, so that the same source gives the same binary
}

// orFromGo fills in what Go stores in a binary that is not a release.
func (b Build) orFromGo() Build {
	if b.Version != "" {
		return b
	}
	b.Version = "dev"
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return b
	}
	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		b.Version = info.Main.Version // go install, or the commit
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			b.Commit = setting.Value
		case "vcs.time":
			b.Date = setting.Value
		}
	}
	return b
}

// System is the Env of the real program.
func System(build Build) Env {
	build = build.orFromGo()
	return Env{
		Version: build.Version,
		Commit:  build.Commit,
		Date:    build.Date,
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
