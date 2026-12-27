//go:build !windows

package output

import "os"

// EnableColor prepares terminals for color. It returns false if one cannot show it.
func EnableColor(...*os.File) bool { return true }
