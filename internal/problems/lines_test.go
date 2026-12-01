package problems

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func readLines(chunks ...string) (lines []string, cut int) {
	l := &lineReader{emit: func(s string) { lines = append(lines, s) }}
	for _, c := range chunks {
		l.write([]byte(c))
	}
	l.close()
	return lines, l.cut
}

func TestLineReaderSplits(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   []string
	}{
		{"one line", []string{"a\n"}, []string{"a"}},
		{"no final line feed", []string{"a\nb"}, []string{"a", "b"}},
		{"carriage return before the line feed", []string{"a\r\nb\r\n"}, []string{"a", "b"}},
		{"lone carriage return kept", []string{"a\rb\n"}, []string{"a\rb"}},
		{"empty lines", []string{"\n\na\n"}, []string{"", "", "a"}},
		{"split across writes", []string{"ab", "c\nd", "e\n"}, []string{"abc", "de"}},
		{"nothing", nil, nil},
		{"colour removed", []string{"\x1b[31merror\x1b[0m: x\n"}, []string{"error: x"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, cut := readLines(c.chunks...)
			if !slices.Equal(got, c.want) || cut != 0 {
				t.Errorf("lines = %q, cut %d, want %q", got, cut, c.want)
			}
		})
	}
}

// The same bytes split into any writes give the same lines.
func TestLineReaderAnySplit(t *testing.T) {
	src := "first\r\nsecond line\n\n\x1b[1mbold\x1b[0m\nlast"
	want, _ := readLines(src)
	rng := rand.New(rand.NewPCG(1, 2))
	for range 1000 {
		var chunks []string
		for rest := src; rest != ""; {
			n := 1 + rng.IntN(len(rest))
			chunks = append(chunks, rest[:n])
			rest = rest[n:]
		}
		if got, _ := readLines(chunks...); !slices.Equal(got, want) {
			t.Fatalf("chunks %q gave %q, want %q", chunks, got, want)
		}
	}
}

// A line over maxLineBytes is read up to the bound once, and counted.
func TestLineReaderCutsLongLines(t *testing.T) {
	long := strings.Repeat("x", maxLineBytes+10)
	got, cut := readLines(long[:100], long[100:]+"\nnext\n")
	if len(got) != 2 || len(got[0]) != maxLineBytes || got[1] != "next" || cut != 1 {
		t.Errorf("got %d lines (first %d bytes), cut %d", len(got), len(got[0]), cut)
	}
	got, cut = readLines(long)
	if len(got) != 1 || len(got[0]) != maxLineBytes || cut != 1 {
		t.Errorf("unterminated: got %d lines, cut %d", len(got), cut)
	}
}

func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"plain":                    "plain",
		"\x1b[1;31mred\x1b[0m":     "red",
		"\x1b[2Kclear":             "clear",
		"\x1b]8;;http://x\x07link": "link",
		"\x1b]0;title\x1b\\text":   "text",
		"a\x1bMb":                  "ab",
		"end\x1b":                  "end",
		"\x1b[12":                  "",
		"ünïcode \x1b[4mü\x1b[24m": "ünïcode ü",
		"\x1b[1ünïcode":            "ünïcode",
		"\x1b[\x1b[31mred":         "red",
		"a\x1béb":                  "aéb",
		"a\x1b\x01b":               "a\x01b",
	}
	for in, want := range cases {
		if got := stripANSI(in); got != want {
			t.Errorf("stripANSI(%q) = %q, want %q", in, got, want)
		}
	}
}
