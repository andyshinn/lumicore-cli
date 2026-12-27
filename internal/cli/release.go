package cli

import (
	"github.com/andyshinn/lumicore-cli/internal/output"
	"github.com/andyshinn/lumicore-cli/internal/release"
)

// release finds a release of the firmware on GitHub: the one with a version, or the latest if that is empty.
// With pre, the latest can be a pre-release.
func (a *App) release(version string, pre bool) (*release.Release, error) {
	source := a.env.Releases
	if source == nil {
		source = release.GitHub(release.CacheFolder(a.env.Getenv))
	}
	source.UserAgent = "lumicore-cli/" + a.env.Version
	if a.Debug {
		source.Log = a.Out.Debug
	}
	if version == "" {
		return source.Latest(a.Ctx, pre)
	}
	return source.Version(a.Ctx, version)
}

// readRelease reads a file of a release, with a progress bar if it has to be downloaded.
func (a *App) readRelease(from *release.Release, file release.File) ([]byte, error) {
	var bar *output.Progress
	data, err := from.Read(a.Ctx, file, func(done int64) {
		if bar == nil {
			bar = a.Out.Progress("Downloading "+file.Name, file.Size)
		}
		bar.Set(done)
	})
	if bar != nil {
		bar.Done()
	}
	return data, err
}
