package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// ConfigEditCmd is "config edit".
type ConfigEditCmd struct {
	Restart bool `help:"Restart the device if the change needs that, and wait for it."`
}

// Help is shown with --help.
func (*ConfigEditCmd) Help() string {
	return "It opens $VISUAL or $EDITOR. If the device refuses the text, the editor opens again with the reason at " +
		"the top. Close it without a change to give up."
}

// Run lets the user edit the config until the device takes it.
func (c *ConfigEditCmd) Run(app *App) error {
	client, err := app.TokenClient()
	if err != nil {
		return err
	}
	if !app.Out.Interactive() {
		e := output.Usage("config edit needs a terminal and no --json")
		e.Hint = "In scripts, use: lumicore config set, or lumicore config apply"
		return e
	}
	config, err := readConfig(app, client)
	if err != nil {
		return err
	}
	if err := client.CheckToken(app.Ctx); err != nil { // not after the user's work
		return err
	}
	file, err := newEditorFile()
	if err != nil {
		return err
	}
	before := config.pretty()
	if err := file.write("Save and close to send this to the device. Without a change, nothing is sent.", before); err != nil {
		file.remove()
		return err
	}
	var refused error
	for {
		err := app.env.Edit(app.env, file.path)
		if app.Ctx.Err() != nil {
			err = app.Ctx.Err()
		}
		if err != nil {
			return file.keep(err)
		}
		text, err := file.read()
		if err != nil {
			return file.keep(err)
		}
		if bytes.Equal(text, before) {
			if refused != nil {
				return file.keep(refused)
			}
			file.remove()
			return app.Out.Result(map[string]bool{"changed": false}, func(t *output.Text) { t.Line("Nothing was changed") })
		}
		saved, err := sendEdited(app, client, config, text)
		if err == nil {
			file.remove()
			return finishConfig(app, client, saved, c.Restart)
		}
		if !canFix(err) {
			return file.keep(err)
		}
		refused, before = err, text
		e := explain(err)
		reason := e.Message
		if e.Key != nil {
			reason = *e.Key + ": " + reason
		}
		if err := file.write("Not saved. "+reason, text); err != nil {
			return file.keep(err)
		}
	}
}

func sendEdited(app *App, client *api.Client, config *deviceConfig, text []byte) (api.Result[api.SavedConfig], error) {
	edited, err := parseDocument(text)
	if err != nil {
		return api.Result[api.SavedConfig]{}, invalidConfig(err.Error())
	}
	config.document = edited
	return config.save(app, client)
}

// canFix tells whether another text could help.
func canFix(err error) bool {
	var refused *api.Error
	if errors.As(err, &refused) {
		return refused.InBody()
	}
	var local *output.Error
	return errors.As(err, &local) && local.Code == "invalid_config"
}

// editorFile is the text while it is edited. After an error it stays, because it is the user's work.
type editorFile struct{ path string }

func newEditorFile() (editorFile, error) {
	file, err := os.CreateTemp("", "lumicore-config-*.json")
	if err != nil {
		return editorFile{}, err
	}
	return editorFile{file.Name()}, file.Close()
}

// write replaces the file only when the new one is complete: it can be all that is left of the user's work.
func (f editorFile) write(comment string, text []byte) error {
	return replaceFile(f.path, func(w io.Writer) error {
		_, err := w.Write(append([]byte("// "+output.Escape(comment)+"\n"), text...))
		return err
	})
}

func (f editorFile) read() ([]byte, error) {
	text, err := os.ReadFile(f.path)
	return withoutComments(text), err
}

func (f editorFile) remove() { _ = os.Remove(f.path) }

func (f editorFile) keep(err error) error {
	e := *explain(err)
	e.Message += ". Your text is in " + f.path
	if e.Exit != output.ExitInterrupted {
		e.Hint = strings.TrimSpace(e.Hint + "\nTo send it: lumicore config apply " + f.path)
	}
	return &e
}

// runEditor opens the editor of the user and waits until it ends. It draws on stderr, because stdout is for
// the result.
func runEditor(env Env, path string) error {
	editor := strings.TrimSpace(env.Getenv("VISUAL"))
	if editor == "" {
		editor = strings.TrimSpace(env.Getenv("EDITOR"))
	}
	var command *exec.Cmd
	if runtime.GOOS == "windows" {
		words := windowsEditor(editor, func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		})
		command = exec.Command(words[0], append(words[1:], path)...)
	} else {
		if editor == "" {
			editor = "vi"
		}
		// It can have options and quotes, so the shell reads it, as with git.
		command = exec.Command("sh", "-c", editor+` "$1"`, "editor", path)
	}
	command.Stdin, command.Stdout, command.Stderr = env.Streams.In, env.Streams.Err, env.Streams.Err
	if err := command.Run(); err != nil {
		return &output.Error{Exit: output.ExitError, Code: "editor_failed", Message: "the editor failed: " + err.Error()}
	}
	return nil
}

// windowsEditor splits a command at its spaces, except within double quotes. A backslash is part of a path. A
// program can also be there without quotes. The result is never empty.
func windowsEditor(command string, exists func(string) bool) []string {
	if command != "" && exists(command) {
		return []string{command}
	}
	var words []string
	word, quoted, started := "", false, false
	for _, r := range command {
		switch {
		case r == '"':
			quoted, started = !quoted, true
		case (r == ' ' || r == '\t') && !quoted:
			if started {
				words = append(words, word)
			}
			word, started = "", false
		default:
			word, started = word+string(r), true
		}
	}
	if started {
		words = append(words, word)
	}
	if len(words) == 0 || words[0] == "" {
		return []string{"notepad"}
	}
	return words
}
