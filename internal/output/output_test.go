package output

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

type buffers struct{ out, err bytes.Buffer }

func terminal(b *buffers, input string) Streams {
	return Streams{
		In: strings.NewReader(input), Out: &b.out, Err: &b.err,
		InTerminal: true, OutTerminal: true, ErrTerminal: true,
	}
}

func pipe(b *buffers) Streams { return Streams{In: strings.NewReader(""), Out: &b.out, Err: &b.err} }

func TestEscape(t *testing.T) {
	tests := map[string]string{
		"Lämp 💡 👩‍🚀":      "Lämp 💡 👩‍🚀",
		"a\x1b[31mb\a":    `a\x1b[31mb\x07`,
		"a\r\nb\tc\x7f":   `a\r\nb\tc\x7f`,
		"\u009b31m":       `\x9b31m`,
		"a\u202eb\u2028c": `a\u202eb\u2028c`,
		"a\x9bb":          "a\ufffdb",
		`C:\new "x"`:      `C:\new "x"`,
	}
	for text, want := range tests {
		if got := Escape(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestText(t *testing.T) {
	var b buffers
	text := func(t *Text) {
		t.Field("Name", "%s", "a\x1bb")
		t.Field("Longer name", "%d", 1)
		t.Table("ÄÄÄ", "B")
		t.Row("x", "1")
		t.Row("xxxxx", "")
		t.Line("end\n")
	}
	if err := New(pipe(&b), false).Result(nil, text); err != nil {
		t.Fatal(err)
	}
	want := "Name         a\\x1bb\nLonger name  1\nÄÄÄ    B\nx      1\nxxxxx\nend\\n\n"
	if got := b.out.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	b.out.Reset()
	streams := terminal(&b, "")
	if err := New(streams, false).Result(nil, text); err != nil || !strings.Contains(b.out.String(), "\x1b[1mÄÄÄ    B\x1b[0m") {
		t.Errorf("no color: %q, %v", b.out.String(), err)
	}
	b.out.Reset()
	streams.NoColor = true
	if err := New(streams, false).Result(nil, text); err != nil || b.out.String() != want {
		t.Errorf("color with NO_COLOR: %q, %v", b.out.String(), err)
	}
}

func TestResultJSON(t *testing.T) {
	var b buffers
	o := New(terminal(&b, ""), true)
	raw := json.RawMessage(`{"z":1.50,"a":"<\u001b` + "\u009b" + `>","big":12345678901234567890}`)
	if err := o.Result(raw, nil); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"z\": 1.50,\n  \"a\": \"<\\u001b\\u009b>\",\n  \"big\": 12345678901234567890\n}\n"
	if got := b.out.String(); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	b.out.Reset()
	for range 2 {
		if err := o.Event(map[string]int{"n": 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.out.String(); got != "{\"n\":1}\n{\"n\":1}\n" {
		t.Errorf("events: %q", got)
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteError(t *testing.T) {
	if err := New(Streams{Out: fullDisk{}}, false).Result(nil, func(t *Text) { t.Line("x") }); err == nil {
		t.Error("no error")
	}
}

func TestMessages(t *testing.T) {
	key := ""
	e := &Error{Code: "script_error", Message: "a\nb", Key: &key, Line: 4, Hint: "do this"}

	var b buffers
	o := New(pipe(&b), false)
	o.Note("note %d", 1)
	o.Warn("w")
	o.Fail(e)
	if got, want := b.err.String(), "note 1\nwarning: w\nerror: : a\\nb\ndo this\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	b = buffers{}
	o = New(terminal(&b, ""), true)
	o.Note("note")
	o.Warn("w")
	o.Fail(e)
	o.Fail(Usage("x"))
	want := `{"warning":{"message":"w"}}` + "\n" +
		`{"error":{"code":"script_error","message":"a\nb","key":"","line":4}}` + "\n" +
		`{"error":{"code":"usage","message":"x"}}` + "\n"
	if got := b.err.String(); got != want || b.out.Len() != 0 {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestConfirm(t *testing.T) {
	ask := func(input string, asJSON, yes bool, change func(*Streams)) (error, string) { //nolint:revive,staticcheck // easier to read
		var b buffers
		s := terminal(&b, input)
		if change != nil {
			change(&s)
		}
		err := New(s, asJSON).Confirm(t.Context(), yes, "Delete %s?", "a\x1b")
		return err, b.err.String()
	}
	for _, input := range []string{"y\n", "YES\r\n", "y"} {
		if err, shown := ask(input, false, false, nil); err != nil || shown != `Delete a\x1b? [y/N] ` {
			t.Errorf("%q: %v, %q", input, err, shown)
		}
	}
	for _, input := range []string{"", "\n", "n\n", "yy\n"} {
		err, _ := ask(input, false, false, nil)
		var e *Error
		if !errors.As(err, &e) || e.Code != "canceled" || e.Exit != ExitError {
			t.Errorf("%q: %v", input, err)
		}
	}
	for name, change := range map[string]func(*Streams){
		"stdin": func(s *Streams) { s.InTerminal = false }, "stderr": func(s *Streams) { s.ErrTerminal = false }, "json": nil,
	} {
		err, shown := ask("y\n", name == "json", false, change)
		var e *Error
		if !errors.As(err, &e) || e.Exit != ExitUsage || shown != "" {
			t.Errorf("%s: %v, %q", name, err, shown)
		}
		if err, _ := ask("", name == "json", true, change); err != nil {
			t.Errorf("%s with --yes: %v", name, err)
		}
	}
}

func TestAsk(t *testing.T) {
	for input, want := range map[string]string{"desk\n": "desk", " a b \r\n": "a b", "\n": "first", "end": "end"} {
		var b buffers
		got, err := New(terminal(&b, input), false).Ask(t.Context(), "Name\x1b", "first")
		if err != nil || got != want || b.err.String() != `Name\x1b [first]: ` {
			t.Errorf("%q: got %q, %v, %q", input, got, err, b.err.String())
		}
	}
	var b buffers
	var e *Error
	if _, err := New(terminal(&b, ""), false).Ask(t.Context(), "Name", "first"); !errors.As(err, &e) || e.Code != "canceled" || strings.Contains(e.Message, "nothing") {
		t.Errorf("at the end of the input: %v", err)
	}
	if _, err := New(pipe(&b), false).Ask(t.Context(), "Name", ""); !errors.As(err, &e) || e.Exit != ExitUsage {
		t.Errorf("in a pipe: %v", err)
	}
}

func TestConfirmIsInterrupted(t *testing.T) {
	var b buffers
	s := terminal(&b, "")
	in, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	s.In = in
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := New(s, false).Confirm(ctx, false, "Delete?"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestProgress(t *testing.T) {
	var b buffers
	p := New(terminal(&b, ""), false).Progress("Upload", 200)
	p.Set(200)
	p.Done()
	if got := b.err.String(); !strings.HasPrefix(got, "\rUpload [....") || !strings.HasSuffix(got, "####] 100%\n") {
		t.Errorf("got %q", got)
	}
	b = buffers{}
	p = New(pipe(&b), false).Progress("Upload", 200)
	p.Set(200)
	p.Done()
	if b.err.Len() != 0 {
		t.Errorf("in a pipe: %q", b.err.String())
	}
	s := terminal(&b, "")
	s.NoColor = true
	p = New(s, false).Progress("Upload", 200)
	p.Set(200)
	p.Done()
	if b.err.Len() != 0 {
		t.Errorf("with NO_COLOR: %q", b.err.String())
	}
}

func TestLocatedError(t *testing.T) {
	var b buffers
	key := "a.default"
	New(terminal(&b, ""), false).Fail(&Error{Message: "dir/x.lua:4: a.default: \x1b no", Key: &key, Line: 4, Located: true})
	if want := `dir/x.lua:4: a.default: \x1b no` + "\n"; b.err.String() != want {
		t.Errorf("got %q, want %q", b.err.String(), want)
	}
}

func TestFile(t *testing.T) {
	content := "a\tb\r\n\x1b[31m\xff\n"
	for name, test := range map[string]struct {
		terminal, json bool
		want           string
	}{
		"pipe":     {want: content},
		"terminal": {terminal: true, want: "a\tb\n" + `\x1b[31m` + "\ufffd\n"},
		"json":     {json: true, want: "{\n  \"a\": 1\n}\n"},
	} {
		var b buffers
		streams := pipe(&b)
		streams.OutTerminal = test.terminal
		if err := New(streams, test.json).File(map[string]int{"a": 1}, []byte(content)); err != nil || b.out.String() != test.want {
			t.Errorf("%s: got %q, %v, want %q", name, b.out.String(), err, test.want)
		}
	}
}
