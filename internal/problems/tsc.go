package problems

import (
	"regexp"
	"strings"
)

// The forms tsc prints (research R12): without a terminal, with --pretty
// (colours removed before these are matched), and without a file.
var (
	tscPlainRE  = regexp.MustCompile(`^(.+?)\((\d+),(\d+)\): (error|warning|message) (TS\d+): (.*)$`)
	tscPrettyRE = regexp.MustCompile(`^(.+?):(\d+):(\d+) - (error|warning|message) (TS\d+): (.*)$`)
	tscGlobalRE = regexp.MustCompile(`^(error|warning|message) (TS\d+): (.*)$`)
)

// tscAdapter reads the TypeScript compiler's text.
type tscAdapter struct {
	r       *Run
	streams [2]tscStream
}

// tscStream is the diagnostic being read in one stream.
type tscStream struct {
	cur        *Problem
	afterBlank bool // a code frame or related information follows
}

func newTscAdapter(r *Run) *tscAdapter { return &tscAdapter{r: r} }

func tscSeverity(word string) string {
	switch word {
	case "warning":
		return SeverityWarning
	case "message":
		return SeverityInfo
	}
	return SeverityError
}

func (a *tscAdapter) line(stream int, text string) {
	s := &a.streams[stream]
	if p, ok := a.header(text); ok {
		a.flush(s)
		s.cur, s.afterBlank = &p, false
		return
	}
	switch {
	case s.cur == nil:
	case strings.TrimSpace(text) == "":
		s.afterBlank = true
	case !s.afterBlank && strings.HasPrefix(text, "  "):
		s.cur.Message = joinMessage(s.cur.Message, strings.TrimSpace(text))
	case !s.afterBlank:
		a.flush(s)
	}
}

// header reads the first line of a diagnostic.
func (a *tscAdapter) header(text string) (Problem, bool) {
	m := tscPlainRE.FindStringSubmatch(text)
	if m == nil {
		m = tscPrettyRE.FindStringSubmatch(text)
	}
	if m != nil {
		return Problem{
			Severity: tscSeverity(m[4]),
			Code:     m[5],
			Message:  m[6],
			File:     a.r.paths.publish(m[1], a.r.env.Dir),
			Line:     atoi(m[2]),
			Column:   atoi(m[3]),
		}, true
	}
	if m := tscGlobalRE.FindStringSubmatch(text); m != nil {
		return Problem{Severity: tscSeverity(m[1]), Code: m[2], Message: m[3]}, true
	}
	return Problem{}, false
}

func (a *tscAdapter) flush(s *tscStream) {
	if s.cur != nil {
		s.cur.Message = capMessage(strings.TrimRight(s.cur.Message, " "))
		a.r.add(*s.cur)
		s.cur = nil
	}
}

func (a *tscAdapter) finish([]byte, bool) {
	for i := range a.streams {
		a.flush(&a.streams[i])
	}
}
