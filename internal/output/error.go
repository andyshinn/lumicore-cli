package output

import "fmt"

// Exit codes. They are an interface (§3 of the design).
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2 // also no host
	ExitUnreachable = 3
	ExitToken       = 4
	ExitRefused     = 5
	ExitConflict    = 6 // the config was changed by someone else
	ExitUpdate      = 7 // the update was not confirmed or was rolled back
	ExitInterrupted = 130
)

// Error is an error as the user sees it. Commands return one if they know the exit code; other
// errors are translated in internal/cli/errors.go.
type Error struct {
	Exit    int
	Code    string // stable, for programs
	Message string
	Key     *string // the field that is wrong
	Line    int     // in a script, 0 if none
	Hint    string  // what to do about it, for people
	// Located means that Message starts with a file and its line, as compilers write them. The text form
	// is then Message alone, so that editors can jump there.
	Located bool
}

func (e *Error) Error() string { return e.Message }

// Usage is the error for a command that was given wrongly.
func Usage(format string, args ...any) *Error {
	return &Error{Exit: ExitUsage, Code: "usage", Message: fmt.Sprintf(format, args...)}
}
