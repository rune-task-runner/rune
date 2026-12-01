package problems

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/rune-task-runner/rune/internal/ast"
)

// lineAdapter turns every line "SEVERITY: MESSAGE" into a problem, and
// records the document it is handed.
type lineAdapter struct {
	r      *Run
	lines  [2][]string
	doc    []byte
	docCut bool
}

func (a *lineAdapter) line(stream int, text string) {
	a.lines[stream] = append(a.lines[stream], text)
	if sev, msg, ok := strings.Cut(text, ": "); ok {
		a.r.add(Problem{Severity: sev, Message: msg})
	}
}

func (a *lineAdapter) finish(doc []byte, cut bool) { a.doc, a.docCut = doc, cut }

func testRun(t *testing.T, spec ast.ProblemsSpec) (*Run, *lineAdapter) {
	t.Helper()
	var ad *lineAdapter
	r := start(spec, Env{Dir: t.TempDir(), Root: t.TempDir()}, func(r *Run) adapter {
		ad = &lineAdapter{r: r}
		return ad
	})
	return r, ad
}

func TestRunKeepsProblemsInOrder(t *testing.T) {
	r, ad := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	fmt.Fprint(r.Stdout(), "error: one\nwarning: two\nerror: one\n")
	fmt.Fprint(r.Stderr(), "info: three\nplain line\n")
	rep := r.Finish(false)
	want := []Problem{{Severity: "error", Message: "one"}, {Severity: "warning", Message: "two"}, {Severity: "info", Message: "three"}}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) || rep.Found != 3 || !rep.Complete || rep.Fallback != "" || len(rep.Warnings) != 0 {
		t.Errorf("report = %+v", rep)
	}
	if rep.Adapter != "go" || rep.Format != "text" || rep.Version != 1 {
		t.Errorf("identity = %s %s %d", rep.Adapter, rep.Format, rep.Version)
	}
	if len(ad.lines[stdoutStream]) != 3 || len(ad.lines[stderrStream]) != 2 {
		t.Errorf("lines = %q", ad.lines)
	}
}

func TestRunBoundsProblems(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	for i := range maxProblems + 5 {
		fmt.Fprintf(r.Stdout(), "error: %d\n", i)
	}
	rep := r.Finish(true)
	if len(rep.Problems) != maxProblems || rep.Found != maxProblems+5 || rep.Complete {
		t.Errorf("kept %d, found %d, complete %v", len(rep.Problems), rep.Found, rep.Complete)
	}
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "more than 100 problems") {
		t.Errorf("warnings = %q", rep.Warnings)
	}
	if rep.Fallback == "" {
		t.Error("an incomplete report has no fallback")
	}
}

func TestRunWarnings(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	r.warn("same")
	r.warn("same")
	for i := range 10 {
		r.warn(fmt.Sprint(i))
	}
	rep := r.Finish(false)
	if len(rep.Warnings) != maxWarnings || rep.Warnings[0] != "same" || rep.Complete {
		t.Errorf("warnings = %q, complete %v", rep.Warnings, rep.Complete)
	}
}

func TestRunCutLineWarns(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	fmt.Fprint(r.Stdout(), strings.Repeat("x", maxLineBytes+1)+"\n")
	fmt.Fprint(r.Stderr(), strings.Repeat("y", maxLineBytes+1)+"\n")
	rep := r.Finish(false)
	if rep.Complete || len(rep.Warnings) != 1 || rep.Warnings[0] != "2 lines were longer than 65536 bytes cut for parsing" {
		t.Errorf("report = %+v", rep.Warnings)
	}
}

func TestRunFallback(t *testing.T) {
	cases := []struct {
		name     string
		output   string
		failed   bool
		fallback bool
	}{
		{"success", "info: x\n", false, false},
		{"failure with an error", "error: x\n", true, false},
		{"failure with a warning only", "warning: x\n", true, true},
		{"failure with nothing", "noise\n", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
			fmt.Fprint(r.Stdout(), c.output)
			if rep := r.Finish(c.failed); (rep.Fallback != "") != c.fallback {
				t.Errorf("fallback = %q", rep.Fallback)
			}
		})
	}
}

// The fallback is the last 20 lines of both streams, in the order written,
// without escape sequences, from at most the last 2 KiB.
func TestRunFallbackTail(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	for i := range 30 {
		w := r.Stdout()
		if i%2 == 1 {
			w = r.Stderr()
		}
		fmt.Fprintf(w, "\x1b[2mline %d\x1b[0m\r\n", i)
	}
	rep := r.Finish(true)
	lines := strings.Split(rep.Fallback, "\n")
	if len(lines) != fallbackLines || lines[0] != "line 10" || lines[19] != "line 29" {
		t.Errorf("fallback = %q", rep.Fallback)
	}
	r, _ = testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	fmt.Fprint(r.Stdout(), strings.Repeat("a", 5000)+"\n"+strings.Repeat("b", 10))
	if rep := r.Finish(true); len(rep.Fallback) > tailBytes || !strings.HasSuffix(rep.Fallback, "bbbbbbbbbb") {
		t.Errorf("fallback of %d bytes ends %q", len(rep.Fallback), rep.Fallback[len(rep.Fallback)-12:])
	}
}

// A document format captures stdout whole, up to the bound, and reads
// stderr by line.
func TestRunDocument(t *testing.T) {
	r, ad := testRun(t, ast.ProblemsSpec{Adapter: "eslint", Format: "json"})
	fmt.Fprint(r.Stdout(), "[{\"a\": 1}]\n")
	fmt.Fprint(r.Stderr(), "error: on stderr\n")
	rep := r.Finish(false)
	if string(ad.doc) != "[{\"a\": 1}]\n" || ad.docCut || len(ad.lines[stdoutStream]) != 0 || rep.Found != 1 {
		t.Errorf("doc %q cut %v, lines %q, found %d", ad.doc, ad.docCut, ad.lines, rep.Found)
	}
	r, ad = testRun(t, ast.ProblemsSpec{Adapter: "tofu", Format: "json"})
	chunk := strings.Repeat("z", 1<<20)
	for range 5 {
		fmt.Fprint(r.Stdout(), chunk)
	}
	r.Finish(false)
	if len(ad.doc) != maxDocumentBytes || !ad.docCut {
		t.Errorf("doc of %d bytes, cut %v", len(ad.doc), ad.docCut)
	}
	r, ad = testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "json"})
	fmt.Fprint(r.Stdout(), "{}\n")
	r.Finish(false)
	if ad.doc != nil || len(ad.lines[stdoutStream]) != 1 {
		t.Error("go json is read by line")
	}
}

// Writes never fail, also after Finish, and memory stays bounded however
// much is written.
func TestRunWritesAreBounded(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	big := strings.Repeat("q", 1<<20)
	for range 50 {
		if n, err := io.WriteString(r.Stdout(), big); n != len(big) || err != nil {
			t.Fatalf("write = %d, %v", n, err)
		}
	}
	short := strings.Repeat("s\n", 1<<19)
	for range 2 {
		_, _ = io.WriteString(r.Stderr(), short)
	}
	if cap(r.readers[stdoutStream].buf) > 2*maxLineBytes || len(r.tail) > tailBytes || cap(r.tail) > 4*tailBytes {
		t.Errorf("line buffer %d, tail %d (cap %d)", cap(r.readers[stdoutStream].buf), len(r.tail), cap(r.tail))
	}
	r.Finish(false)
	if n, err := io.WriteString(r.Stdout(), "late\n"); n != 5 || err != nil {
		t.Errorf("write after Finish = %d, %v", n, err)
	}
}

func TestRunConcurrentWrites(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	var wg sync.WaitGroup
	for name, w := range map[string]io.Writer{"out": r.Stdout(), "err": r.Stderr()} {
		wg.Go(func() {
			for i := range 200 {
				fmt.Fprintf(w, "error: %s %d\n", name, i)
			}
		})
	}
	wg.Wait()
	if rep := r.Finish(false); rep.Found != 400 || len(rep.Problems) != maxProblems {
		t.Errorf("found %d, kept %d", rep.Found, len(rep.Problems))
	}
}

func TestStartReadsNothingForAnAdapterNotBuilt(t *testing.T) {
	r := Start(ast.ProblemsSpec{Adapter: "none", Format: "text"}, Env{Dir: t.TempDir(), Root: t.TempDir()})
	fmt.Fprint(r.Stdout(), "error: x\n")
	if rep := r.Finish(false); rep.Found != 0 || !rep.Complete {
		t.Errorf("report = %+v", rep)
	}
}

func TestMessageBounds(t *testing.T) {
	long := strings.Repeat("m", maxMessageBytes+10)
	if got := capMessage(long); len(got) != maxMessageBytes {
		t.Errorf("capMessage kept %d bytes", len(got))
	}
	// A cut inside a character keeps none of it.
	wide := strings.Repeat("m", maxMessageBytes-1) + "ü"
	if got := capMessage(wide); got != wide[:maxMessageBytes-1] {
		t.Errorf("capMessage split a character: %q", got[len(got)-2:])
	}
	if got := joinMessage("a", "b"); got != "a\nb" {
		t.Errorf("joinMessage = %q", got)
	}
	if got := joinMessage(long[:maxMessageBytes], "more"); len(got) != maxMessageBytes {
		t.Errorf("joinMessage past the bound kept %d bytes", len(got))
	}
	if plural(1, "line was", "lines were") != "1 line was" || plural(3, "x", "ys") != "3 ys" {
		t.Error("plural")
	}
}

// FR-008: a secret the stream masker missed because the JSON escaped it is
// masked once the document is decoded.
func TestJSONFormsMaskDecodedText(t *testing.T) {
	const secret = `p&ss"w<rd`
	const escaped = `p&ss\"w<rd`
	mask := func(s string) string { return strings.ReplaceAll(s, secret, "***") }
	cases := []struct {
		adapter, stdout string
	}{
		{"go", `{"Action":"output","Package":"example.com/app","Test":"TestX","Output":"    x_test.go:3: token ` + escaped + `\n"}` + "\n" +
			`{"Action":"fail","Package":"example.com/app","Test":"TestX"}` + "\n"},
		{"eslint", `[{"filePath":"a.js","messages":[{"ruleId":"r","severity":2,"message":"token ` + escaped + `","line":1,"column":1}]}]` + "\n"},
		{"tofu", `{"format_version":"1.0","diagnostics":[{"severity":"error","summary":"token ` + escaped + `","detail":"` + escaped + `"}]}` + "\n"},
	}
	for _, c := range cases {
		t.Run(c.adapter, func(t *testing.T) {
			dir := t.TempDir()
			r := Start(ast.ProblemsSpec{Adapter: c.adapter, Format: "json"}, Env{Dir: dir, Root: dir, Mask: mask})
			_, _ = r.Stdout().Write([]byte(c.stdout))
			rep := r.Finish(true)
			if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Message, "token ***") {
				t.Fatalf("problems = %+v, warnings %v", rep.Problems, rep.Warnings)
			}
			if strings.Contains(fmt.Sprint(rep), secret) {
				t.Errorf("the report holds the secret: %+v", rep)
			}
		})
	}
}

// FR-008: the fallback quotes the stream, where a JSON encoder escaped the
// secret past the stream masker; the line is shown decoded and masked.
func TestRunFallbackMasksEscapedSecrets(t *testing.T) {
	const secret = `a<b&c"d`
	const escaped = "a\\u003cb\\u0026c\\\"d"
	mask := func(s string) string { return strings.ReplaceAll(s, secret, "***") }
	dir := t.TempDir()
	r := Start(ast.ProblemsSpec{Adapter: "go", Format: "json"}, Env{Dir: dir, Root: dir, Mask: mask})
	fmt.Fprint(r.Stdout(), `{"Action":"output","Package":"example.com/app","Output":"token `+escaped+`\n"}`+"\n")
	rep := r.Finish(true)
	if strings.Contains(rep.Fallback, escaped) || !strings.Contains(rep.Fallback, "token ***") {
		t.Errorf("fallback = %q", rep.Fallback)
	}
}

func TestMaskEscaped(t *testing.T) {
	mask := func(s string) string { return strings.ReplaceAll(s, "a&b", "***") }
	cases := map[string]string{
		"plain a&b":                         "plain a&b",
		"{\"x\":\"a\\u0026c\"}":             "{\"x\":\"a\\u0026c\"}",
		"{\"x\":\"a\\u0026b\"}":             "{\"x\":\"***\"}",
		"{\"x\":\"\\\"a\\u0026b\\\"\\\\\"}": "{\"x\":\"\"***\"\\\"}",
	}
	for in, want := range cases {
		if got := maskEscaped(in, mask); got != want {
			t.Errorf("maskEscaped(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnescapeJSON(t *testing.T) {
	bad := string(utf8.RuneError)
	cases := map[string]string{
		"a\\u003cb\\u0026c":       "a<b&c",
		`\"\\\/\b\f\n\r\t`:        "\"\\/\b\f\n\r\t",
		"\\ud83d\\ude00":          string(rune(0x1F600)),
		"\\ud83dx":                bad + "x",
		"\\ud83d\\u0041":          bad + "A",
		"\\x \\u12 \\u12G4 end\\": "\\x \\u12 \\u12G4 end\\",
		"é\\u00e9":                "éé",
	}
	for in, want := range cases {
		if got := unescapeJSON(in); got != want {
			t.Errorf("unescapeJSON(%q) = %q, want %q", in, got, want)
		}
	}
}

// A problem printed again past the bound is counted once.
func TestRunCountsRepeatsPastTheBoundOnce(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	for i := range maxProblems {
		fmt.Fprintf(r.Stdout(), "error: m%d\n", i)
	}
	fmt.Fprint(r.Stdout(), strings.Repeat("error: extra\n", 5))
	if rep := r.Finish(true); rep.Found != maxProblems+1 || rep.Complete {
		t.Errorf("found %d, complete %v", rep.Found, rep.Complete)
	}
}

// Past maxCounted distinct problems, a repeat is counted again: what is
// remembered stays bounded.
func TestCountOnceBound(t *testing.T) {
	r, _ := testRun(t, ast.ProblemsSpec{Adapter: "go", Format: "text"})
	countOnce(r, "a")
	countOnce(r, "a")
	if r.found != 1 {
		t.Fatalf("found %d after a repeat", r.found)
	}
	for i := range maxCounted {
		countOnce(r, i)
	}
	if len(r.counted) != maxCounted {
		t.Errorf("%d remembered, want %d", len(r.counted), maxCounted)
	}
	countOnce(r, "b")
	countOnce(r, "b")
	if r.found != 1+maxCounted+2 {
		t.Errorf("found %d", r.found)
	}
}
