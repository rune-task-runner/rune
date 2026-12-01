package problems

import (
	"fmt"
	"hash/maphash"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/rune-task-runner/rune/internal/ast"
)

// The severities of a problem.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// The bounds of a run (research R18).
const (
	maxProblems      = 100     // problems a run keeps; more are counted
	maxCounted       = 1000    // problems past the bound counted once each
	maxWarnings      = 5       // distinct warnings a run keeps
	maxMessageBytes  = 4 << 10 // of the tool's text in one message
	maxDocumentBytes = 4 << 20 // of a JSON or XML document
	tailBytes        = 2048    // of the output kept for the fallback text
	fallbackLines    = 20
	parserVersion    = 1
)

// The streams of a body.
const (
	stdoutStream = 0
	stderrStream = 1
)

// Problem is one diagnostic an adapter read. Message and Severity are always
// set; the rest only when the tool stated them.
type Problem struct {
	Message  string
	Severity string
	File     string
	Line     int
	Column   int
	Code     string
	Package  string
	Test     string
}

// Report is what one parsed body run gives.
type Report struct {
	Adapter, Format string
	Version         int
	Problems        []Problem
	// Found counts every problem recognised, those past the bound too.
	Found int
	// Complete is false when the list may be missing problems; Warnings say
	// why.
	Complete bool
	Warnings []string
	// Fallback is the last lines of the run's own output, when the list is
	// incomplete or the body failed with no error among its problems.
	Fallback string
}

// Env is where a body runs.
type Env struct {
	Dir  string              // the absolute directory the body runs in
	Root string              // the absolute directory of the Runefile
	Mask func(string) string // masks secrets in text read from a report file or decoded from JSON
}

// adapter reads one task's output. Run calls it with its lock held, so an
// adapter needs no lock of its own.
type adapter interface {
	// line reads one line of a stream, escape sequences removed.
	line(stream int, text string)
	// finish reads the captured stdout of a document format (nil for a line
	// format; cut when it passed maxDocumentBytes) and adds what is left.
	finish(doc []byte, cut bool)
}

// Run parses the output of one body. Its writers are safe for concurrent
// use: a body writes stdout and stderr from different goroutines.
type Run struct {
	mu       sync.Mutex
	spec     ast.ProblemsSpec
	env      Env
	paths    *paths
	ad       adapter
	readers  [2]lineReader
	document bool // stdout is one document, captured rather than read by line
	doc      []byte
	docCut   bool
	tail     []byte

	problems   []Problem
	seen       map[Problem]bool
	counted    map[uint64]bool // hashes of problems past the bound
	seed       maphash.Seed
	found      int
	warnings   []string
	incomplete bool
	finished   bool
}

// Start begins a run of the body of a task with spec, before the body
// starts.
func Start(spec ast.ProblemsSpec, env Env) *Run {
	return start(spec, env, newAdapter)
}

func start(spec ast.ProblemsSpec, env Env, mk func(*Run) adapter) *Run {
	if env.Mask == nil {
		env.Mask = func(s string) string { return s }
	}
	r := &Run{spec: spec, env: env, seen: map[Problem]bool{}, counted: map[uint64]bool{}, seed: maphash.MakeSeed()}
	r.paths = newPaths(env.Dir, env.Root)
	r.document = spec.Format == "json" && spec.Adapter != "go"
	r.ad = mk(r)
	for i := range r.readers {
		r.readers[i].emit = func(line string) { r.ad.line(i, line) }
	}
	return r
}

// newAdapter builds the adapter of a run's spec.
func newAdapter(r *Run) adapter {
	switch r.spec.Adapter {
	case "go":
		return newGoAdapter(r)
	case "tsc":
		return newTscAdapter(r)
	case "eslint":
		return newESLintAdapter(r)
	case "pytest":
		return newPytestAdapter(r)
	case "tofu":
		return newTofuAdapter(r)
	default:
		return nopAdapter{}
	}
}

// nopAdapter reads nothing.
type nopAdapter struct{}

func (nopAdapter) line(int, string)    {}
func (nopAdapter) finish([]byte, bool) {}

// Stdout is the writer of the body's standard output.
func (r *Run) Stdout() io.Writer { return streamWriter{r, stdoutStream} }

// Stderr is the writer of the body's standard error.
func (r *Run) Stderr() io.Writer { return streamWriter{r, stderrStream} }

type streamWriter struct {
	r      *Run
	stream int
}

// Write never fails, so a writer beside it in an io.MultiWriter always gets
// every byte.
func (w streamWriter) Write(p []byte) (int, error) {
	r := w.r
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return len(p), nil
	}
	r.keepTail(p)
	if w.stream == stdoutStream && r.document {
		room := maxDocumentBytes - len(r.doc)
		if len(p) > room {
			r.docCut = true
		}
		r.doc = append(r.doc, p[:min(room, len(p))]...)
		return len(p), nil
	}
	r.readers[w.stream].write(p)
	return len(p), nil
}

// keepTail keeps the last tailBytes bytes of both streams in the order they
// arrived.
func (r *Run) keepTail(p []byte) {
	if len(p) >= tailBytes {
		r.tail = append(r.tail[:0], p[len(p)-tailBytes:]...)
		return
	}
	r.tail = append(r.tail, p...)
	if over := len(r.tail) - tailBytes; over > 0 {
		r.tail = r.tail[:copy(r.tail, r.tail[over:])]
	}
}

// add keeps a problem, unless an equivalent one is kept or the run holds
// maxProblems. Past the bound it is counted and the list is incomplete.
func (r *Run) add(p Problem) {
	if r.seen[p] {
		return
	}
	if len(r.problems) >= maxProblems {
		countOnce(r, p)
		return
	}
	r.found++
	r.seen[p] = true
	r.problems = append(r.problems, p)
}

// countOnce counts a problem past the bound, once for equal ones. Past
// maxCounted of them it no longer remembers, and counts each.
func countOnce[T comparable](r *Run, v T) {
	h := maphash.Comparable(r.seed, v)
	if r.counted[h] {
		return
	}
	if len(r.counted) < maxCounted {
		r.counted[h] = true
	}
	r.overflow()
}

// overflow counts a problem past the bound.
func (r *Run) overflow() {
	r.found++
	r.warn(fmt.Sprintf("more than %d problems were found; the rest are not listed", maxProblems))
}

// warn records why the list may be incomplete. The same text is kept once.
// It is masked: a decoder's error can quote what it read, and a report file
// or a decoded JSON string was never masked as a stream.
func (r *Run) warn(text string) {
	text = r.env.Mask(text)
	r.incomplete = true
	if len(r.warnings) < maxWarnings && !slices.Contains(r.warnings, text) {
		r.warnings = append(r.warnings, text)
	}
}

// Finish reads what is left once the body returned and its writers were
// flushed, and returns the report. failed says whether the body failed.
func (r *Run) Finish(failed bool) Report {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finished = true
	cut := 0
	for i := range r.readers {
		r.readers[i].close()
		cut += r.readers[i].cut
	}
	if cut > 0 {
		r.warn(fmt.Sprintf("%s longer than %d bytes cut for parsing", plural(cut, "line was", "lines were"), maxLineBytes))
	}
	r.ad.finish(r.docOrNil(), r.docCut)
	rep := Report{
		Adapter:  r.spec.Adapter,
		Format:   r.spec.Format,
		Version:  parserVersion,
		Problems: r.problems,
		Found:    r.found,
		Complete: !r.incomplete && r.found == len(r.problems),
		Warnings: r.warnings,
	}
	if !rep.Complete || failed && !slices.ContainsFunc(r.problems, func(p Problem) bool { return p.Severity == SeverityError }) {
		rep.Fallback = lastLines(r.tail, fallbackLines, r.env.Mask)
	}
	return rep
}

func (r *Run) docOrNil() []byte {
	if !r.document {
		return nil
	}
	return r.doc
}

// lastLines is the last n lines of b, escape sequences and carriage returns
// removed, and secrets a JSON encoder escaped masked.
func lastLines(b []byte, n int, mask func(string) string) string {
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		lines[i] = maskEscaped(stripANSI(strings.TrimSuffix(l, "\r")), mask)
	}
	return strings.Join(lines, "\n")
}

// maskEscaped masks a secret that a JSON encoder escaped in line. The stream
// was masked as written, and `a\u0026b` there does not read as `a&b`. A line
// that holds one is shown decoded, with the secret masked.
func maskEscaped(line string, mask func(string) string) string {
	if !strings.Contains(line, `\`) {
		return line
	}
	decoded := unescapeJSON(line)
	if masked := mask(decoded); masked != decoded {
		return masked
	}
	return line
}

// unescapeJSON decodes every JSON string escape in s. A backslash that starts
// none is kept.
func unescapeJSON(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := unescapeAt(s[i:])
		if n == 0 {
			b.WriteByte(s[i])
			i++
			continue
		}
		b.WriteRune(r)
		i += n
	}
	return b.String()
}

// unescapeAt decodes the JSON escape at the start of s and returns its length
// in bytes, or 0 when s starts with none.
func unescapeAt(s string) (rune, int) {
	if len(s) < 2 || s[0] != '\\' {
		return 0, 0
	}
	if i := strings.IndexByte(`"\/bfnrt`, s[1]); i >= 0 {
		return rune("\"\\/\b\f\n\r\t"[i]), 2
	}
	r, ok := escapedUnit(s)
	if !ok {
		return 0, 0
	}
	if utf16.IsSurrogate(r) {
		if low, ok := escapedUnit(s[6:]); ok {
			if d := utf16.DecodeRune(r, low); d != utf8.RuneError {
				return d, 12
			}
		}
		return utf8.RuneError, 6
	}
	return r, 6
}

// escapedUnit reads a \uXXXX escape at the start of s.
func escapedUnit(s string) (rune, bool) {
	if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
		return 0, false
	}
	v, err := strconv.ParseUint(s[2:6], 16, 16)
	return rune(v), err == nil
}

// plural writes n with the singular or plural phrase.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// joinMessage appends a continuation line to a message, keeping at most
// maxMessageBytes of the tool's text.
func joinMessage(msg, more string) string {
	if len(msg) >= maxMessageBytes {
		return msg
	}
	return capMessage(msg + "\n" + more)
}

// capMessage keeps at most maxMessageBytes of a message, never half a
// character.
func capMessage(msg string) string {
	if len(msg) <= maxMessageBytes {
		return msg
	}
	keep := maxMessageBytes
	for keep > 0 && !utf8.RuneStart(msg[keep]) {
		keep--
	}
	return msg[:keep]
}
