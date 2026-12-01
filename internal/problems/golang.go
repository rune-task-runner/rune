package problems

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The forms go build, go vet and go test print (research R8).
var (
	// A compiler or vet error in column 1, with the "vet: " go vet puts
	// before a type error. The file ends at the first ".go:" and a number,
	// so a drive letter, a space or a colon inside it is kept.
	goCompilerRE = regexp.MustCompile(`^(?:vet: )?((?:[A-Za-z]:)?[^\s:][^:]*?\.go):(\d+)(?::(\d+))?: (.*)$`)
	// A test log location: an indented FILE.go:LINE: MESSAGE.
	goLocationRE = regexp.MustCompile(`^(\s+)((?:[A-Za-z]:)?[^:]*?\.go):(\d+): (.*)$`)
	goResultRE   = regexp.MustCompile(`^\s*--- (FAIL|PASS|SKIP): (\S+)`)
	goRunRE      = regexp.MustCompile(`^=== (RUN|CONT|NAME|PAUSE)\s+(\S+)`)
	goPackageRE  = regexp.MustCompile(`^(FAIL|ok|\?)\s+(\S+)(?:\s+(.*))?$`)
)

// maxPending bounds the test log locations held until their test's result
// in the verbose and the JSON forms, and the failed tests one package line
// waits for.
const maxPending = 100

// maxTracked bounds the packages and tests the adapter keeps state for, so
// that its memory does not grow with the output: failed packages, packages
// with a problem, tests and packages still printing, and tests that lost a
// location to maxPending.
const maxTracked = 1000

const (
	goTooManyPending = "more than 100 test log locations were waiting for a test result; some problems may be missing"
	goTooManyFailed  = "more than 100 failed tests were waiting for their package line; some problems may be missing"
	goTooManyTracked = "more than 1000 packages or tests were followed at once; some problems may be missing"
	goNoEvents       = `no go test -json events were found; run go test with -json, or remove format="json"`
	goUnfinished     = "a test that printed log locations did not finish; its locations are not listed"
)

// goItem is a problem being read: its message may still grow, and its
// package may not be known yet.
type goItem struct {
	p Problem
	// byName says the file is a bare name go test printed, which is in its
	// package's directory.
	byName bool
	// fromHeader says the package came from a "# PKG" header, which go vet
	// does not repeat before each package's findings.
	fromHeader bool
}

// goAdapter reads go build, go vet and go test output, and with
// format="json" the events of go test -json.
type goAdapter struct {
	r       *Run
	json    bool
	streams [2]*goStream
	pending int // test log locations held in either stream or the events

	// failedPkgs are the packages that failed, in order, with the reason
	// go printed; failedSet holds their names. pkgHasProblem marks the
	// packages with a problem of their own.
	failedPkgs    []goPackageFailure
	failedSet     map[string]bool
	pkgHasProblem map[string]bool
	overTracked   bool // maxTracked was reached and warned of

	events, badEvents int
	tests             map[goTestKey]*goTest
	builds            map[string]*goItem // the compiler error being read per package
}

type goPackageFailure struct{ pkg, reason string }

type goTestKey struct{ pkg, test string }

// goTest is a test of the JSON events that has not ended yet.
type goTest struct {
	pending    []*goItem
	last       *goItem
	lastIndent int
	lost       bool // a location was dropped by maxPending
	problem    bool // a problem of its own was added (a panic)
}

func newGoAdapter(r *Run) *goAdapter {
	a := &goAdapter{
		r:             r,
		json:          r.spec.Format == "json",
		failedSet:     map[string]bool{},
		pkgHasProblem: map[string]bool{},
		tests:         map[goTestKey]*goTest{},
		builds:        map[string]*goItem{},
	}
	for i := range a.streams {
		a.streams[i] = &goStream{a: a, pending: map[string][]*goItem{}, lost: map[string]bool{}}
	}
	return a
}

func (a *goAdapter) line(stream int, text string) {
	if a.json && stream == stdoutStream && strings.HasPrefix(text, "{") {
		var ev goEvent
		if err := json.Unmarshal([]byte(text), &ev); err != nil || ev.Action == "" {
			a.badEvents++
			return
		}
		// The stream was masked as JSON, where a secret with a quote, a
		// backslash, <, > or & is escaped: mask the decoded text again.
		mask := a.r.env.Mask
		ev.Package, ev.Test, ev.Output, ev.ImportPath = mask(ev.Package), mask(ev.Test), mask(ev.Output), mask(ev.ImportPath)
		a.events++
		a.event(ev)
		return
	}
	a.streams[stream].line(text)
}

func (a *goAdapter) finish([]byte, bool) {
	for _, s := range a.streams {
		s.finish()
	}
	for _, pkg := range slices.Sorted(maps.Keys(a.builds)) {
		a.emit(a.builds[pkg], "")
	}
	for _, f := range a.failedPkgs {
		if a.pkgHasProblem[f.pkg] {
			continue
		}
		msg := "package failed"
		if f.reason != "" {
			msg += " " + f.reason
		}
		a.add(Problem{Severity: SeverityError, Message: msg, Package: f.pkg})
	}
	for _, t := range a.tests {
		if len(t.pending) > 0 {
			a.r.warn(goUnfinished)
			break
		}
	}
	if a.json && a.events == 0 {
		a.r.warn(goNoEvents)
	}
	switch {
	case a.badEvents == 1:
		a.r.warn(`1 line that starts with "{" is not a go test -json event`)
	case a.badEvents > 1:
		a.r.warn(fmt.Sprintf(`%d lines that start with "{" are not go test -json events`, a.badEvents))
	}
}

// emit adds a problem that is complete: its file published, its package
// pkg when it has none.
func (a *goAdapter) emit(it *goItem, pkg string) {
	p := it.p
	if p.Package == "" {
		p.Package = pkg
	}
	switch {
	case p.File == "":
	case it.byName:
		if file, ok := a.r.paths.packageFile(p.Package, p.File); ok {
			p.File = file
		}
	default:
		if it.fromHeader && !a.inPackage(p.File, p.Package) {
			p.Package = ""
		}
		p.File = a.r.paths.publish(p.File, a.r.env.Dir)
	}
	a.add(p)
}

// inPackage reports whether a file a compiler error names can be in pkg: it
// is false only when the module maps pkg to a directory and the file is
// elsewhere.
func (a *goAdapter) inPackage(file, pkg string) bool {
	dir, ok := a.r.paths.packageDir(pkg)
	if !ok || isWindowsAbs(file) && !filepath.IsAbs(file) {
		return true
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(a.r.env.Dir, file)
	}
	return filepath.Dir(file) == dir
}

// add adds a problem. Its package is marked only while there is room: the
// problems the run keeps come first, so every package among them is marked,
// and a package missed past the bound only adds a "package failed" that is
// counted, not listed.
func (a *goAdapter) add(p Problem) {
	p.Message = capMessage(strings.TrimRight(p.Message, " \t"))
	if p.Package != "" && len(a.pkgHasProblem) < maxTracked {
		a.pkgHasProblem[p.Package] = true
	}
	a.r.add(p)
}

func (a *goAdapter) failPackage(pkg, reason string) {
	if a.failedSet[pkg] || !a.room(len(a.failedPkgs)) {
		return
	}
	a.failedSet[pkg] = true
	a.failedPkgs = append(a.failedPkgs, goPackageFailure{pkg, reason})
}

// room reports whether state of n entries may take one more. The first
// time it may not, the list is marked incomplete.
func (a *goAdapter) room(n int) bool {
	if n < maxTracked {
		return true
	}
	if !a.overTracked {
		a.overTracked = true
		a.r.warn(goTooManyTracked)
	}
	return false
}

// goPackage is a package path as go printed it, without the brackets of a
// vet header and the " [PKG.test]" of a test variant.
func goPackage(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	if before, _, found := strings.Cut(s, " ["); found {
		s = before
	}
	return s
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func indentOf(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }

// goStream reads the text of one stream.
type goStream struct {
	a        *goAdapter
	pkg      string  // the package of compiler errors, from the last # header
	verbose  bool    // an === RUN line was seen
	cur      string  // the test whose output follows
	compiler *goItem // the compiler error being read
	last     *goItem // the test location a deeper line continues
	lastIn   int
	held     []*goItem // test problems waiting for their package line
	settled  int       // held items known to differ from each other
	heldSet  map[goItem]bool
	over     *goItem  // the item past the bound, counted once it is final
	failed   []string // tests that failed since the last package line
	pending  map[string][]*goItem
	lost     map[string]bool
}

func (s *goStream) line(text string) {
	if s.compiler != nil {
		if strings.HasPrefix(text, "\t") {
			s.compiler.p.Message = joinMessage(s.compiler.p.Message, strings.TrimSpace(text))
			return
		}
		s.hold(s.compiler)
		s.compiler = nil
	}
	if m := goRunRE.FindStringSubmatch(text); m != nil {
		s.verbose, s.last, s.cur = true, nil, m[2]
		if m[1] == "PAUSE" {
			s.cur = ""
		}
		return
	}
	if m := goResultRE.FindStringSubmatch(text); m != nil {
		s.result(m[1], m[2])
		return
	}
	if m := goPackageRE.FindStringSubmatch(text); m != nil {
		s.endPackage(goPackage(m[2]))
		if m[1] == "FAIL" {
			reason := ""
			if strings.HasPrefix(m[3], "[") {
				reason = m[3]
			}
			s.a.failPackage(goPackage(m[2]), reason)
		}
		return
	}
	if pkg, ok := strings.CutPrefix(text, "# "); ok {
		s.pkg, s.last = goPackage(pkg), nil
		return
	}
	if msg, ok := strings.CutPrefix(text, "panic: "); ok {
		s.hold(&goItem{p: Problem{Severity: SeverityError, Message: "panic: " + msg, Test: s.cur}})
		s.last = nil
		return
	}
	if m := goCompilerRE.FindStringSubmatch(text); m != nil {
		s.compiler = &goItem{p: Problem{Severity: SeverityError, File: m[1], Line: atoi(m[2]), Column: atoi(m[3]), Message: m[4], Package: s.pkg}, fromHeader: s.pkg != ""}
		s.last = nil
		return
	}
	if m := goLocationRE.FindStringSubmatch(text); m != nil {
		it := &goItem{p: Problem{Severity: SeverityError, File: m[2], Line: atoi(m[3]), Message: m[4], Test: s.cur}, byName: !strings.ContainsAny(m[2], `/\`)}
		if s.verbose {
			s.addPending(it)
		} else {
			s.hold(it)
		}
		s.last, s.lastIn = it, len(m[1])
		return
	}
	if s.last != nil && strings.TrimSpace(text) != "" && indentOf(text) > s.lastIn {
		s.last.p.Message = joinMessage(s.last.p.Message, strings.TrimSpace(text))
		return
	}
	s.last = nil
}

// result reads a --- FAIL, PASS or SKIP line. In the default form a failed
// test's locations follow it; in the verbose form they came before.
func (s *goStream) result(kind, name string) {
	s.last = nil
	if kind != "FAIL" {
		if s.verbose {
			s.dropPending(name)
		}
		return
	}
	if len(s.failed) < maxPending {
		s.failed = append(s.failed, name)
	} else {
		s.a.r.warn(goTooManyFailed)
	}
	if !s.verbose {
		s.cur = name
		return
	}
	if s.lost[name] {
		s.a.r.warn(goTooManyPending)
	}
	for _, it := range s.pending[name] {
		s.hold(it)
	}
	s.dropPending(name)
}

// hold keeps a problem until the stream's next package line or its end, so
// the order of the problems never depends on how the two streams
// interleaved. Past maxProblems it is only counted, as Run.add would.
func (s *goStream) hold(it *goItem) {
	s.settle()
	if len(s.held) >= maxProblems {
		s.over = it
		return
	}
	s.held = append(s.held, it)
}

// settle drops a copy of an earlier held problem, so that the bound counts
// distinct problems, and counts the item past the bound. Only the item held
// last can still grow by continuation lines: it is final once another comes
// or the package ends.
func (s *goStream) settle() {
	if n := len(s.held); n > s.settled {
		if last := *s.held[n-1]; s.heldSet[last] {
			s.held = s.held[:n-1]
		} else {
			if s.heldSet == nil {
				s.heldSet = map[goItem]bool{}
			}
			s.heldSet[last] = true
		}
		s.settled = len(s.held)
	}
	if s.over != nil {
		if !s.heldSet[*s.over] {
			countOnce(s.a.r, *s.over)
		}
		s.over = nil
	}
}

func (s *goStream) addPending(it *goItem) {
	if s.a.pending >= maxPending {
		if !s.lost[s.cur] && s.a.room(len(s.lost)) {
			s.lost[s.cur] = true
		}
		return
	}
	s.pending[s.cur] = append(s.pending[s.cur], it)
	s.a.pending++
}

func (s *goStream) dropPending(name string) {
	s.a.pending -= len(s.pending[name])
	delete(s.pending, name)
	delete(s.lost, name)
}

// endPackage gives the held problems their package, adds "test failed" for
// each failed test that printed no location and has no failed subtest, and
// starts the next package.
func (s *goStream) endPackage(pkg string) {
	s.settle()
	tested := map[string]bool{}
	for _, it := range s.held {
		tested[it.p.Test] = true
		s.a.emit(it, pkg)
	}
	for _, name := range s.failed {
		sub := slices.ContainsFunc(s.failed, func(other string) bool { return strings.HasPrefix(other, name+"/") })
		if !tested[name] && !sub {
			s.a.add(Problem{Severity: SeverityError, Message: "test failed", Test: name, Package: pkg})
		}
	}
	for name := range s.pending {
		if len(s.pending[name]) > 0 {
			s.a.r.warn(goUnfinished)
		}
		s.dropPending(name)
	}
	// A test that lost every location to the bound and never ended: its
	// name must not carry the loss to a test of the same name in the next
	// package.
	if len(s.lost) > 0 {
		s.a.r.warn(goTooManyPending)
		clear(s.lost)
	}
	s.held, s.settled, s.failed, s.cur, s.last = nil, 0, nil, "", nil
	clear(s.heldSet)
}

func (s *goStream) finish() {
	if s.compiler != nil {
		s.hold(s.compiler)
		s.compiler = nil
	}
	s.endPackage("")
}

// goEvent is one go test -json event (cmd/test2json).
type goEvent struct {
	Action      string
	Package     string
	Test        string
	Output      string
	ImportPath  string
	FailedBuild string
}

func (a *goAdapter) event(ev goEvent) {
	key := goTestKey{ev.Package, ev.Test}
	switch ev.Action {
	case "output":
		for _, line := range eventLines(ev.Output) {
			if ev.Test != "" {
				a.testOutput(key, line)
			} else if msg, ok := strings.CutPrefix(line, "panic: "); ok {
				a.add(Problem{Severity: SeverityError, Message: "panic: " + msg, Package: ev.Package})
			}
		}
	case "build-output":
		pkg := goPackage(ev.ImportPath)
		for _, line := range eventLines(ev.Output) {
			a.buildOutput(pkg, line)
		}
	case "build-fail":
		pkg := goPackage(ev.ImportPath)
		if it := a.builds[pkg]; it != nil {
			a.emit(it, "")
			delete(a.builds, pkg)
		}
		a.failPackage(pkg, "[build failed]")
	case "fail":
		if ev.Test == "" {
			reason := ""
			if ev.FailedBuild != "" {
				reason = "[build failed]"
			}
			a.failPackage(ev.Package, reason)
			return
		}
		a.testFailed(key)
	case "pass", "skip":
		if t := a.tests[key]; t != nil {
			a.pending -= len(t.pending)
			delete(a.tests, key)
		}
	}
}

// eventLines splits an event's output into lines, without escape sequences
// or a final carriage return.
func eventLines(out string) []string {
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	for i, l := range lines {
		lines[i] = stripANSI(strings.TrimSuffix(l, "\r"))
	}
	return lines
}

// testOutput reads a line a test printed. Only a panic and a location need
// the test's state, so other lines make none.
func (a *goAdapter) testOutput(key goTestKey, line string) {
	if msg, ok := strings.CutPrefix(line, "panic: "); ok {
		a.add(Problem{Severity: SeverityError, Message: "panic: " + msg, Test: key.test, Package: key.pkg})
		if t := a.test(key); t != nil {
			t.problem, t.last = true, nil
		}
		return
	}
	if m := goLocationRE.FindStringSubmatch(line); m != nil {
		t := a.test(key)
		if t == nil {
			return
		}
		it := &goItem{p: Problem{Severity: SeverityError, File: m[2], Line: atoi(m[3]), Message: m[4], Test: key.test, Package: key.pkg}, byName: !strings.ContainsAny(m[2], `/\`)}
		if a.pending >= maxPending {
			t.lost = true
		} else {
			t.pending = append(t.pending, it)
			a.pending++
		}
		t.last, t.lastIndent = it, len(m[1])
		return
	}
	t := a.tests[key]
	if t == nil {
		return
	}
	if t.last != nil && strings.TrimSpace(line) != "" && indentOf(line) > t.lastIndent {
		t.last.p.Message = joinMessage(t.last.p.Message, strings.TrimSpace(line))
		return
	}
	t.last = nil
}

// test is the state of a test that has not ended, made when there is room.
func (a *goAdapter) test(key goTestKey) *goTest {
	t := a.tests[key]
	if t == nil && a.room(len(a.tests)) {
		t = &goTest{}
		a.tests[key] = t
	}
	return t
}

// testFailed adds a failed test's locations, or "test failed" when it
// printed none and no subtest of it failed. Subtests end before their
// parent, so a failed one marks its parents.
func (a *goAdapter) testFailed(key goTestKey) {
	t := a.tests[key]
	if t == nil {
		t = &goTest{}
	}
	delete(a.tests, key)
	a.pending -= len(t.pending)
	if t.lost {
		a.r.warn(goTooManyPending)
	}
	for _, it := range t.pending {
		a.emit(it, key.pkg)
	}
	if i := strings.LastIndex(key.test, "/"); i >= 0 {
		if parent := a.test(goTestKey{key.pkg, key.test[:i]}); parent != nil {
			parent.problem = true
		}
	}
	if len(t.pending) == 0 && !t.problem {
		a.add(Problem{Severity: SeverityError, Message: "test failed", Test: key.test, Package: key.pkg})
	}
}

// buildOutput reads a line of a package's build output: compiler errors and
// their tab-indented continuation lines.
func (a *goAdapter) buildOutput(pkg, line string) {
	if it := a.builds[pkg]; it != nil {
		if strings.HasPrefix(line, "\t") {
			it.p.Message = joinMessage(it.p.Message, strings.TrimSpace(line))
			return
		}
		a.emit(it, "")
		delete(a.builds, pkg)
	}
	if m := goCompilerRE.FindStringSubmatch(line); m != nil && a.room(len(a.builds)) {
		a.builds[pkg] = &goItem{p: Problem{Severity: SeverityError, File: m[1], Line: atoi(m[2]), Column: atoi(m[3]), Message: m[4], Package: pkg}}
	}
}
