package output

import (
	"os"

	"golang.org/x/sys/windows"
)

// EnableColor prepares terminals for color. It returns false if one cannot show it.
func EnableColor(files ...*os.File) bool {
	for _, file := range files {
		console := windows.Handle(file.Fd())
		var mode uint32
		if windows.GetConsoleMode(console, &mode) != nil {
			continue // not a console, so it gets no color anyway
		}
		if windows.SetConsoleMode(console, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
			return false
		}
	}
	return true
}
