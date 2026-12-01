package problems

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The forms pytest prints (research R14).
var (
	pytestSectionRE  = regexp.MustCompile(`^=+ (.*?) =+$`)
	pytestBlockRE    = regexp.MustCompile(`^_{3,} (.+?) _{3,}$`)
	pytestCapturedRE = regexp.MustCompile(`^-+ Captured .* -+$`)
	pytestLocationRE = regexp.MustCompile(`^(.+?):(\d+): (\S.*)$`)
	pytestSummaryRE  = regexp.MustCompile(`^(FAILED|ERROR) (.+)$`)
)

// pytestAdapter reads pytest's report on stdout or, with report="PATH", the
// JUnit XML file pytest --junitxml=PATH writes.
type pytestAdapter struct {
	r       *Run
	section string // "failures", "errors", "summary" or ""
	cur     *pytestBlock
	blocks  []*pytestBlock
	extra   []Problem // summary lines no block matched
	// dropped counts the blocks past the bound: their summary lines match
	// no kept block and are already counted.
	dropped int
	report  *pytestReport
}

// pytestBlock is one failure or error of the FAILURES or ERRORS section.
type pytestBlock struct {
	name     string
	message  string
	eIndent  int // the spaces after "E" on the first E line; -1 before it
	file     string
	line     int
	code     string
	test     string
	matched  bool
	captured bool // a "Captured" section began: its lines are the test's output
}

func newPytestAdapter(r *Run) *pytestAdapter {
	a := &pytestAdapter{r: r}
	if r.spec.Report != "" {
		a.report = newPytestReport(r.env, r.spec.Report)
	}
	return a
}

func newBlock(name string) *pytestBlock { return &pytestBlock{name: name, eIndent: -1} }

// line reads stdout, where pytest prints; with a report, nothing.
func (a *pytestAdapter) line(stream int, text string) {
	if a.report != nil || stream != stdoutStream {
		return
	}
	if m := pytestSectionRE.FindStringSubmatch(text); m != nil {
		a.endBlock()
		switch m[1] {
		case "FAILURES":
			a.section = "failures"
		case "ERRORS":
			a.section = "errors"
		case "short test summary info":
			a.section = "summary"
		default:
			a.section = ""
		}
		return
	}
	switch a.section {
	case "failures", "errors":
		if m := pytestBlockRE.FindStringSubmatch(text); m != nil {
			a.endBlock()
			a.cur = newBlock(m[1])
			return
		}
		if a.cur != nil {
			a.cur.read(text)
		}
	case "summary":
		if m := pytestSummaryRE.FindStringSubmatch(text); m != nil {
			nodeid, msg := splitSummary(m[2])
			a.summary(m[1], nodeid, msg)
		}
	}
}

// read reads a line of a block: its E lines are the message, and its last
// FILE:LINE: NAME line, NAME not "in ...", the location and the code.
func (b *pytestBlock) read(text string) {
	if b.captured || pytestCapturedRE.MatchString(text) {
		b.captured = true
		return
	}
	if text == "E" || strings.HasPrefix(text, "E ") {
		body := text[1:]
		n := len(body) - len(strings.TrimLeft(body, " "))
		if b.eIndent < 0 {
			b.eIndent = n
		}
		body = body[min(n, b.eIndent):]
		if b.message == "" {
			b.message = capMessage(body)
		} else {
			b.message = joinMessage(b.message, body)
		}
		return
	}
	if m := pytestLocationRE.FindStringSubmatch(text); m != nil && !strings.HasPrefix(m[3], "in ") {
		b.file, b.line, b.code = m[1], atoi(m[2]), m[3]
	}
}

func (a *pytestAdapter) endBlock() {
	if a.cur == nil {
		return
	}
	if len(a.blocks) >= maxProblems {
		a.r.overflow()
		a.dropped++
	} else {
		a.blocks = append(a.blocks, a.cur)
	}
	a.cur = nil
}

// splitSummary splits "NODEID - MESSAGE" at the first " - " outside the
// brackets of a parametrized test's id.
func splitSummary(rest string) (nodeid, msg string) {
	depth := 0
	for i := 0; i < len(rest); i++ {
		switch {
		case rest[i] == '[':
			depth++
		case rest[i] == ']' && depth > 0:
			depth--
		case depth == 0 && strings.HasPrefix(rest[i:], " - "):
			return rest[:i], rest[i+3:]
		}
	}
	return rest, ""
}

// summary matches a FAILED or ERROR line to the first block it names, in
// order, and gives it the node id; a line no block matches is a problem of
// its own.
func (a *pytestAdapter) summary(kind, nodeid, msg string) {
	path, tail := nodeid, ""
	if before, after, found := strings.Cut(nodeid, "::"); found {
		path, tail = before, strings.ReplaceAll(after, "::", ".")
	}
	for _, b := range a.blocks {
		if b.matched {
			continue
		}
		collection := kind == "ERROR" && tail == "" && b.name == "ERROR collecting "+path
		setup := kind == "ERROR" && tail != "" && strings.HasSuffix(b.name, " of "+tail)
		if tail != "" && b.name == tail || collection || setup {
			b.matched = true
			if collection {
				b.file = path
			} else {
				b.test = nodeid
			}
			return
		}
	}
	if a.dropped > 0 {
		a.dropped--
		return
	}
	p := Problem{Severity: SeverityError, Message: msg, Test: nodeid}
	if tail == "" {
		p.File, p.Test = path, ""
	}
	if p.Message == "" {
		p.Message = strings.ToLower(kind)
	}
	if len(a.extra) >= maxProblems {
		a.r.overflow()
		return
	}
	a.extra = append(a.extra, p)
}

func (a *pytestAdapter) finish([]byte, bool) {
	if a.report != nil {
		a.report.read(a)
		return
	}
	a.endBlock()
	for _, b := range a.blocks {
		test := b.test
		if test == "" && !strings.HasPrefix(b.name, "ERROR collecting ") {
			test = b.name
		}
		a.addBlock(b, test, "")
	}
	for _, p := range a.extra {
		p.File = a.r.paths.publish(p.File, a.r.env.Dir)
		a.r.add(p)
	}
}

// addBlock adds a block's problem, its message the E lines, or fallback
// when it has none.
func (a *pytestAdapter) addBlock(b *pytestBlock, test, fallback string) {
	msg := b.message
	if msg == "" {
		msg = fallback
	}
	if msg == "" {
		msg = "test failed"
	}
	p := Problem{Severity: SeverityError, Message: capMessage(msg), Code: b.code, Test: test}
	if b.file != "" {
		p.File = a.r.paths.publish(b.file, a.r.env.Dir)
		if b.line > 0 {
			p.Line = b.line
		}
	}
	a.r.add(p)
}

// pytestReport is the report file of a run and its state before the body
// started.
type pytestReport struct {
	name    string // as the Runefile writes it
	rel     string // inside the project, from the Runefile's directory
	outside bool
	before  fs.FileInfo // nil when it did not exist
	// sum hashes its content before the body when it was a regular file: a
	// file system with coarse times can show a rewrite with the same time
	// and size.
	sum    uint64
	summed bool
	seed   maphash.Seed
}

func newPytestReport(env Env, name string) *pytestReport {
	rep := &pytestReport{name: name}
	dir, err := filepath.Rel(env.Root, env.Dir)
	if err != nil || dir == ".." || strings.HasPrefix(dir, ".."+string(filepath.Separator)) || filepath.IsAbs(dir) {
		rep.outside = true
		return rep
	}
	rep.rel = filepath.Join(dir, filepath.FromSlash(name))
	if root, err := os.OpenRoot(env.Root); err == nil {
		rep.before, _ = root.Stat(rep.rel)
		if data, _, err := readRegular(root, rep.rel); err == nil {
			rep.seed = maphash.MakeSeed()
			rep.sum, rep.summed = maphash.Bytes(rep.seed, data), true
		}
		_ = root.Close()
	}
	return rep
}

// errNotRegular is a report path that holds something other than a file.
var errNotRegular = errors.New("not a regular file")

// readRegular reads at most maxDocumentBytes+1 bytes of the regular file
// rel, without waiting for a writer: a named pipe the body put in its place
// cannot stall the call.
func readRegular(root *os.Root, rel string) ([]byte, fs.FileInfo, error) {
	f, err := root.OpenFile(rel, os.O_RDONLY|openNonBlock, 0)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
	return data, fi, err
}

// unchanged says the report is the one left before the body: the same time
// and size, and the same content when it was read before.
func (rep *pytestReport) unchanged(fi fs.FileInfo, data []byte) bool {
	if rep.before == nil || !fi.ModTime().Equal(rep.before.ModTime()) || fi.Size() != rep.before.Size() {
		return false
	}
	return !rep.summed || maphash.Bytes(rep.seed, data) == rep.sum
}

func (rep *pytestReport) notWritten() string {
	return fmt.Sprintf("the report %s was not written during this run; run pytest with --junitxml=%s, or remove report=%q", rep.name, rep.name, rep.name)
}

func (rep *pytestReport) notInside() string {
	return fmt.Sprintf("the report %s is not a regular file inside the project", rep.name)
}

// read reads the report when it is a regular file inside the project,
// written during the run (research R14).
func (rep *pytestReport) read(a *pytestAdapter) {
	if rep.outside {
		a.r.warn(rep.notInside())
		return
	}
	root, err := os.OpenRoot(a.r.env.Root)
	if err != nil {
		a.r.warn(rep.notInside())
		return
	}
	defer func() { _ = root.Close() }()
	data, fi, err := readRegular(root, rep.rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		a.r.warn(rep.notWritten())
		return
	case err != nil:
		a.r.warn(rep.notInside())
		return
	case rep.unchanged(fi, data):
		a.r.warn(rep.notWritten())
		return
	}
	cut := len(data) > maxDocumentBytes
	if cut {
		data = data[:maxDocumentBytes]
	}
	if err := a.readJUnit(data); err != nil {
		if cut {
			a.r.warn(fmt.Sprintf("the report %s passed %d bytes; problems after that point are not listed", rep.name, maxDocumentBytes))
		} else {
			a.r.warn(fmt.Sprintf("the report %s is not valid JUnit XML: %v", rep.name, err))
		}
	}
}

// readJUnit adds a problem for each testcase with a failure or an error.
// Every text of the file is masked before it is read.
func (a *pytestAdapter) readJUnit(data []byte) error {
	mask := a.r.env.Mask
	dec := xml.NewDecoder(bytes.NewReader(data))
	var test string
	inCase := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "testcase":
				inCase, test = true, junitTest(el)
			case "failure", "error":
				if !inCase {
					continue
				}
				var body struct {
					Message string `xml:"message,attr"`
					Text    string `xml:",chardata"`
				}
				if err := dec.DecodeElement(&body, &el); err != nil {
					return err
				}
				b := newBlock("")
				for line := range strings.SplitSeq(mask(body.Text), "\n") {
					b.read(strings.TrimSuffix(line, "\r"))
				}
				a.addBlock(b, mask(test), mask(body.Message))
			}
		case xml.EndElement:
			if el.Name.Local == "testcase" {
				inCase = false
			}
		}
	}
}

// junitTest is the test of a testcase: classname.name, or name alone.
func junitTest(el xml.StartElement) string {
	var class, name string
	for _, at := range el.Attr {
		switch at.Name.Local {
		case "classname":
			class = at.Value
		case "name":
			name = at.Value
		}
	}
	if class == "" {
		return name
	}
	return class + "." + name
}
