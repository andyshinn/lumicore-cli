// Package output writes results, errors and progress, and asks questions (§3 of the design). Only
// this package and Kong's help write to stdout and stderr.
package output

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Streams are the standard streams and what is known about them.
type Streams struct {
	In       io.Reader
	Out, Err io.Writer

	InTerminal, OutTerminal, ErrTerminal bool

	NoColor bool
	// ReadSecret reads a line from the terminal without showing it.
	ReadSecret func(context.Context) (string, error)
}

// Output is where commands write.
type Output struct {
	s    Streams
	json bool
}

// New makes an Output. With asJSON, stdout gets JSON only, and nothing is asked.
func New(s Streams, asJSON bool) *Output { return &Output{s: s, json: asJSON} }

// JSON tells whether the output is JSON.
func (o *Output) JSON() bool { return o.json }

// Interactive tells whether questions can be asked.
func (o *Output) Interactive() bool { return !o.json && o.s.InTerminal && o.s.ErrTerminal }

// Result writes the one result of a command: value as JSON, or what text makes. For an answer of the
// device, value is its Raw, so that no field is lost.
func (o *Output) Result(value any, text func(*Text)) error {
	if !o.json {
		t := &Text{color: o.s.OutTerminal && !o.s.NoColor}
		text(t)
		return o.write([]byte(t.String()))
	}
	line, err := encode(value)
	if err != nil {
		return err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, line, "", "  "); err != nil {
		return err
	}
	return o.write(pretty.Bytes())
}

// Event is like Result for commands that run on: one JSON object per line, or lines of text.
func (o *Output) Event(value any, text func(*Text)) error {
	if !o.json {
		return o.Result(value, text)
	}
	line, err := encode(value)
	if err != nil {
		return err
	}
	return o.write(line)
}

// File writes a text file of the device to stdout: value with --json, otherwise the file itself, byte for
// byte. Only in a terminal its control characters are escaped, except line ends and tabs.
func (o *Output) File(value any, content []byte) error {
	switch {
	case o.json:
		return o.Result(value, nil)
	case !o.s.OutTerminal:
		return o.write(content)
	}
	lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
	for i, line := range lines {
		cells := strings.Split(line, "\t")
		for j := range cells {
			cells[j] = Escape(cells[j])
		}
		lines[i] = strings.Join(cells, "\t")
	}
	return o.write([]byte(strings.Join(lines, "\n")))
}

// Shell writes what a shell reads: a script, or the answers to one. It is the same with --json, because the
// user can have set LUMICORE_JSON for everything.
func (o *Output) Shell(text string) error { return o.write([]byte(text)) }

// encode returns one line with its end. Raw JSON keeps its numbers and the order of its fields.
func encode(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, fmt.Errorf("cannot write the result as JSON: %w", err)
	}
	return escapeJSON(out.Bytes()), nil
}

func (o *Output) write(text []byte) error {
	if _, err := o.s.Out.Write(text); err != nil {
		return fmt.Errorf("cannot write the result: %w", err)
	}
	return nil
}

func (o *Output) errLine(text string) { _, _ = io.WriteString(o.s.Err, text+"\n") }

func (o *Output) errJSON(value any) {
	if line, err := encode(value); err == nil {
		_, _ = o.s.Err.Write(line)
	}
}

func (o *Output) errColor() bool { return o.s.ErrTerminal && !o.s.NoColor }

// Note tells people something that is not the result, on stderr. It is left out with --json.
func (o *Output) Note(format string, args ...any) {
	if !o.json {
		o.errLine(Escape(fmt.Sprintf(format, args...)))
	}
}

// Warn tells about a problem that does not stop the command. With --json it is one line,
// {"warning": {"message": "..."}}.
func (o *Output) Warn(format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	if o.json {
		o.errJSON(map[string]any{"warning": map[string]string{"message": message}})
		return
	}
	o.errLine(style(o.errColor(), bold, "warning:") + " " + Escape(message))
}

// Debug writes a line for --debug.
func (o *Output) Debug(line string) { o.errLine("debug: " + Escape(line)) }

// Fail writes an error to stderr.
func (o *Output) Fail(e *Error) {
	if o.json {
		type body struct {
			Code    string  `json:"code"`
			Message string  `json:"message"`
			Key     *string `json:"key,omitempty"`
			Line    int     `json:"line,omitempty"`
		}
		o.errJSON(map[string]body{"error": {e.Code, e.Message, e.Key, e.Line}})
		return
	}
	message := e.Message
	if e.Located {
		o.errLine(Escape(message))
	} else {
		if e.Key != nil {
			message = *e.Key + ": " + message
		}
		o.errLine(style(o.errColor(), red, "error:") + " " + Escape(message))
	}
	if e.Hint != "" {
		o.errLine(Escape(e.Hint))
	}
}

// Confirm asks before something that cannot be undone. yes is the --yes flag. It returns nil to go on.
func (o *Output) Confirm(ctx context.Context, yes bool, format string, args ...any) error {
	question := fmt.Sprintf(format, args...)
	if yes {
		return nil
	}
	if !o.Interactive() {
		e := Usage("%s This needs --yes, because nobody can be asked", question)
		e.Code = "confirmation_needed"
		return e
	}
	_, _ = io.WriteString(o.s.Err, Escape(question)+" [y/N] ")
	answer, err := o.readLine(ctx)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	}
	return &Error{Exit: ExitError, Code: "canceled", Message: "canceled, nothing was changed"}
}

// Ask asks for a line of text. Check Interactive first. An empty answer is initial, which is shown if
// there is one. The end of the input cancels.
func (o *Output) Ask(ctx context.Context, prompt, initial string) (string, error) {
	if !o.Interactive() {
		return "", Usage("%s cannot be asked for here", prompt)
	}
	text := Escape(prompt)
	if initial != "" {
		text += " [" + Escape(initial) + "]"
	}
	_, _ = io.WriteString(o.s.Err, text+": ")
	answer, err := o.readLine(ctx)
	if errors.Is(err, io.EOF) && answer == "" {
		o.errLine("")
		// Not that nothing was changed: only the command knows that.
		return "", &Error{Exit: ExitError, Code: "canceled", Message: "canceled"}
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if answer = strings.TrimSpace(answer); answer == "" {
		return initial, nil
	}
	return answer, nil
}

// Secret asks for something that must not be shown. Check Interactive first. Spaces around the answer are
// kept, because a password can have them.
func (o *Output) Secret(ctx context.Context, prompt string) (string, error) {
	if !o.Interactive() || o.s.ReadSecret == nil {
		return "", Usage("%s cannot be asked for here", prompt)
	}
	_, _ = io.WriteString(o.s.Err, Escape(prompt)+": ")
	text, err := o.s.ReadSecret(ctx)
	o.errLine("")
	return text, err
}

// readLine reads byte by byte, so that it takes nothing of what follows. It stops waiting on Ctrl-C.
func (o *Output) readLine(ctx context.Context) (string, error) {
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		var line []byte
		one := make([]byte, 1)
		for {
			n, err := o.s.In.Read(one)
			if n > 0 && one[0] == '\n' {
				err = nil
			} else if n > 0 {
				line = append(line, one[0])
			}
			if err != nil || (n > 0 && one[0] == '\n') {
				done <- result{string(line), err}
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		o.errLine("")
		return "", ctx.Err()
	case r := <-done:
		return r.text, r.err
	}
}

// Progress shows how far something is. It draws a bar in a terminal, and nothing otherwise or with NO_COLOR.
type Progress struct {
	o     *Output
	label string
	total int64
	shown int
	last  time.Time
}

// Progress starts a bar. Call Set while it goes on and Done at the end, also after an error.
func (o *Output) Progress(label string, total int64) *Progress {
	p := &Progress{o: o, label: Escape(label), total: total, shown: -1}
	p.Set(0)
	return p
}

// Set draws the bar if it has changed.
func (p *Progress) Set(done int64) {
	if p.o.json || !p.o.s.ErrTerminal || p.o.s.NoColor || p.total <= 0 {
		return
	}
	percent := int(min(max(done, 0), p.total) * 100 / p.total)
	if percent == p.shown || (percent < 100 && time.Since(p.last) < 100*time.Millisecond) {
		return
	}
	p.shown, p.last = percent, time.Now()
	const width = 30
	full := percent * width / 100
	_, _ = fmt.Fprintf(p.o.s.Err, "\r%s [%s%s] %3d%%", p.label, strings.Repeat("#", full), strings.Repeat(".", width-full), percent)
}

// Done ends the line of the bar.
func (p *Progress) Done() {
	if p.shown >= 0 {
		p.o.errLine("")
		p.shown = -1
	}
}
