package problems

import (
	"bytes"
	"strings"
)

// maxLineBytes is the most of one line an adapter reads (research R6).
const maxLineBytes = 64 << 10

// lineReader splits one stream into lines. It holds at most maxLineBytes of
// the current line, drops the rest, and counts the lines it cut.
type lineReader struct {
	buf  []byte
	over bool // the current line passed maxLineBytes
	cut  int  // lines that passed maxLineBytes
	emit func(line string)
}

// write reads p. A line ends at a line feed; a carriage return before it is
// removed, and terminal escape sequences are stripped before emit sees it.
func (l *lineReader) write(p []byte) {
	for len(p) > 0 {
		chunk, rest, found := bytes.Cut(p, []byte{'\n'})
		take := min(len(chunk), maxLineBytes-len(l.buf))
		l.buf = append(l.buf, chunk[:take]...)
		if take < len(chunk) {
			l.over = true
		}
		if !found {
			return
		}
		l.flush()
		p = rest
	}
}

// close emits a last line that has no line feed.
func (l *lineReader) close() {
	if len(l.buf) > 0 || l.over {
		l.flush()
	}
}

func (l *lineReader) flush() {
	line := strings.TrimSuffix(string(l.buf), "\r")
	if l.over {
		l.cut++
	}
	l.buf, l.over = l.buf[:0], false
	l.emit(stripANSI(line))
}

// stripANSI removes terminal escape sequences: CSI (colour, cursor), OSC
// (titles, links) ended by BEL or ESC \, and two-byte escapes.
func stripANSI(s string) string {
	if !strings.ContainsRune(s, 0x1b) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != 0x1b {
			b.WriteByte(s[i])
			i++
			continue
		}
		switch {
		case i+1 >= len(s):
			i++
		case s[i+1] == '[':
			// Parameter and intermediate bytes, then a final byte. A
			// sequence broken before its final byte ends there, so the
			// text after it is kept.
			j := i + 2
			for j < len(s) && 0x20 <= s[j] && s[j] <= 0x3f {
				j++
			}
			if j < len(s) && 0x40 <= s[j] && s[j] <= 0x7e {
				j++
			}
			i = j
		case s[i+1] == ']':
			j := i + 2
			for j < len(s) {
				if s[j] == 0x07 {
					j++
					break
				}
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
		case 0x20 <= s[i+1] && s[i+1] <= 0x7e:
			// A two-byte escape.
			i += 2
		default:
			// No escape: only ESC goes, never half of the character after it.
			i++
		}
	}
	return b.String()
}
