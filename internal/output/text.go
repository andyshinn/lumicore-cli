package output

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text collects the text form of a result. It escapes control characters in everything that it gets,
// because names and messages come from the network.
type Text struct {
	color  bool
	out    strings.Builder
	header bool
	rows   [][]string
}

// Line adds a line.
func (t *Text) Line(format string, args ...any) {
	t.flush()
	t.out.WriteString(Escape(fmt.Sprintf(format, args...)) + "\n")
}

// Field adds a line with a name and a value. The values of lines that follow each other are aligned.
func (t *Text) Field(name, format string, args ...any) {
	if t.header {
		t.flush()
	}
	t.rows = append(t.rows, []string{Escape(name), Escape(fmt.Sprintf(format, args...))})
}

// Table starts a table with the names of its columns. Row adds to it.
func (t *Text) Table(columns ...string) {
	t.flush()
	t.header = true
	t.Row(columns...)
}

// Row adds a row to the table.
func (t *Text) Row(cells ...string) {
	row := make([]string, len(cells))
	for i, cell := range cells {
		row[i] = Escape(cell)
	}
	t.rows = append(t.rows, row)
}

func (t *Text) flush() {
	var widths []int
	for _, row := range t.rows {
		for i, cell := range row {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for n, row := range t.rows {
		var line strings.Builder
		for i, cell := range row {
			line.WriteString(cell)
			if i < len(row)-1 {
				line.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell)+2))
			}
		}
		text := strings.TrimRight(line.String(), " ")
		if n == 0 && t.header {
			text = style(t.color, bold, text)
		}
		t.out.WriteString(text + "\n")
	}
	t.rows, t.header = nil, false
}

func (t *Text) String() string {
	t.flush()
	return t.out.String()
}

const (
	bold = "1"
	red  = "31"
)

func style(color bool, code, text string) string {
	if !color {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// Escape makes text safe for a terminal and keeps it on one line.
func Escape(text string) string {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, string(utf8.RuneError))
	}
	if strings.IndexFunc(text, unsafeRune) < 0 {
		return text
	}
	var out strings.Builder
	for _, r := range text {
		switch {
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\t':
			out.WriteString(`\t`)
		case r == '\r':
			out.WriteString(`\r`)
		case unsafeRune(r) && r < 0x100:
			fmt.Fprintf(&out, `\x%02x`, r)
		case unsafeRune(r):
			fmt.Fprintf(&out, `\u%04x`, r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// Control characters, line ends, and those that change the direction of the text around them.
func unsafeRune(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r)
}

// escapeJSON does the same for JSON that is ready. There, such characters can only be in strings.
func escapeJSON(text []byte) []byte {
	var out strings.Builder
	for _, r := range string(text) {
		if r != '\n' && unsafeRune(r) {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteRune(r)
		}
	}
	return []byte(out.String())
}
