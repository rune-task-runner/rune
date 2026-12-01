package mcpserver

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The severities of a problem (spec 063).
const (
	ProblemError   = "error"
	ProblemWarning = "warning"
	ProblemInfo    = "info"
)

// Problem is one diagnostic a task's output reported (spec 063). Message and
// Severity are always set; the other fields only when the tool stated them.
// The server sets Adapter and Task from the report the problem belongs to.
type Problem struct {
	Message  string `json:"message"`
	Severity string `json:"severity"`
	Adapter  string `json:"adapter"`
	Task     string `json:"task"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Code     string `json:"code,omitempty"`
	Package  string `json:"package,omitempty"`
	Test     string `json:"test,omitempty"`
}

// ProblemReport is one run of a task with [problems] in a call: which parser
// read it, what it found, and whether the list may be missing problems.
type ProblemReport struct {
	Task    string `json:"task"`
	Adapter string `json:"adapter"`
	Format  string `json:"format"`
	Version int    `json:"version"`
	// Found counts the problems the parser recognised. The server raises it
	// to at least len(Problems).
	Found int `json:"found"`
	// Listed is how many of them the result's list holds. The server sets
	// it.
	Listed int `json:"listed"`
	// Complete is false when the list may be missing problems; the server
	// also clears it when it leaves one of the report's problems out.
	Complete bool     `json:"complete"`
	Warnings []string `json:"warnings,omitempty"`
	Fallback string   `json:"fallback,omitempty"`
	// Problems are the report's problems. They are listed in the result's
	// problems field, not in the report.
	Problems []Problem `json:"-"`
}

// Problems is what the tasks with [problems] in a call reported (spec 063).
type Problems struct {
	// Reports holds one report per parsed body run, in the order the
	// engine chose. Every string must already be masked: the server bounds
	// them and knows no secret.
	Reports []ProblemReport
	// Omitted counts the reports the server left out past the first
	// maxResultReports. The server sets it.
	Omitted int
}

// The bounds of the problems of a result (spec 063 contracts/mcp-results.md).
const (
	maxResultProblems  = 100
	maxResultReports   = 20
	maxMessageBytes    = 512
	maxCodeBytes       = 64
	maxIdentityBytes   = 256 // package, test
	maxLabelBytes      = 32  // adapter, format
	maxReportWarnings  = 5
	maxWarningBytes    = 256
	maxFallbackBytes   = 2048
	maxTextProblems    = 20
	problemsSectionTop = "[problems - from rune]"
)

// boundProblems returns p with every field cleaned and cut, at most
// maxResultReports reports and maxResultProblems problems in report order,
// and each report's Listed, Found and Complete set to match.
func boundProblems(p *Problems) *Problems {
	kept := p.Reports[:min(len(p.Reports), maxResultReports)]
	out := &Problems{Reports: make([]ProblemReport, len(kept)), Omitted: len(p.Reports) - len(kept)}
	listed := 0
	for i, rep := range kept {
		b := ProblemReport{
			Task:     boundField(rep.Task, maxNameBytes),
			Adapter:  boundField(rep.Adapter, maxLabelBytes),
			Format:   boundField(rep.Format, maxLabelBytes),
			Version:  rep.Version,
			Found:    max(rep.Found, len(rep.Problems)),
			Complete: rep.Complete,
			Fallback: keepEnd(cleanText(rep.Fallback, true), maxFallbackBytes),
		}
		for _, w := range rep.Warnings[:min(len(rep.Warnings), maxReportWarnings)] {
			b.Warnings = append(b.Warnings, boundField(w, maxWarningBytes))
		}
		for _, prob := range rep.Problems {
			if listed >= maxResultProblems {
				break
			}
			b.Problems = append(b.Problems, boundProblem(prob, b.Task, b.Adapter))
			listed++
		}
		b.Listed = len(b.Problems)
		if b.Listed < b.Found {
			b.Complete = false
		}
		if left := len(rep.Problems) - b.Listed; left > 0 {
			b.Warnings = withResultBound(b.Warnings, left)
		}
		out.Reports[i] = b
	}
	return out
}

// withResultBound adds the warning of a report that lost left problems to
// the result's bound. It takes the place of the last warning when the
// report has maxReportWarnings already, since only the server knows it.
func withResultBound(warnings []string, left int) []string {
	w := "a result lists at most " + strconv.Itoa(maxResultProblems) + " problems; " + strconv.Itoa(left) + " of this report's are left out"
	return append(warnings[:min(len(warnings), maxReportWarnings-1)], w)
}

// boundProblem returns p cleaned and cut, with the report's task and
// adapter, and a location that never states a column without a line or a
// line without a file.
func boundProblem(p Problem, task, adapter string) Problem {
	p.Task, p.Adapter = task, adapter
	p.Message = cutField(cleanText(p.Message, true), maxMessageBytes)
	switch p.Severity {
	case ProblemError, ProblemWarning, ProblemInfo:
	default:
		p.Severity = ProblemError
	}
	p.File = boundField(p.File, maxFileBytes)
	p.Code = boundField(p.Code, maxCodeBytes)
	p.Package = boundField(p.Package, maxIdentityBytes)
	p.Test = boundField(p.Test, maxIdentityBytes)
	if p.File == "" || p.Line < 1 {
		p.Line = 0
	}
	if p.Line == 0 || p.Column < 1 {
		p.Column = 0
	}
	return p
}

// problemList is the problems of all reports, in report order. It is never
// nil, so an empty list is written as [].
func problemList(p *Problems) []Problem {
	list := []Problem{}
	for _, rep := range p.Reports {
		list = append(list, rep.Problems...)
	}
	return list
}

// renderProblems is the problems section of the text, with no final line
// feed. Its problems are the first maxTextProblems of problemList, in order.
func renderProblems(p *Problems) string {
	var b strings.Builder
	b.WriteString(problemsSectionTop)
	shown, total := 0, 0
	for _, rep := range p.Reports {
		total += len(rep.Problems)
		b.WriteString("\n" + rep.Task + ": " + rep.Adapter + " " + rep.Format + ", " + countOf(rep.Found, "problem"))
		if rep.Listed != rep.Found {
			b.WriteString(", " + strconv.Itoa(rep.Listed) + " listed")
		}
		if !rep.Complete {
			b.WriteString(", incomplete")
		}
		for _, w := range rep.Warnings {
			b.WriteString("\nwarning: " + w)
		}
		for _, prob := range rep.Problems {
			if shown == maxTextProblems {
				break
			}
			b.WriteString("\n" + renderProblem(prob))
			shown++
		}
	}
	if hidden := total - shown; hidden > 0 {
		b.WriteString("\n[" + countOf(hidden, "more problem") + " not shown]")
	}
	if p.Omitted > 0 {
		b.WriteString("\n[" + countOf(p.Omitted, "more report") + " left out, with their problems]")
	}
	return b.String()
}

// renderProblem is one problem of the section: its location, severity, the
// first line of its message, code and identity, then each further line of
// the message indented by 4 spaces.
func renderProblem(p Problem) string {
	var b strings.Builder
	if p.File != "" {
		b.WriteString(p.File)
		if p.Line > 0 {
			b.WriteString(":" + strconv.Itoa(p.Line))
			if p.Column > 0 {
				b.WriteString(":" + strconv.Itoa(p.Column))
			}
		}
		b.WriteString(": ")
	}
	first, rest, _ := strings.Cut(p.Message, "\n")
	b.WriteString(p.Severity + ": " + first)
	if p.Code != "" {
		b.WriteString(" [" + p.Code + "]")
	}
	var identity []string
	if p.Test != "" {
		identity = append(identity, "test "+p.Test)
	}
	if p.Package != "" {
		identity = append(identity, "package "+p.Package)
	}
	if len(identity) > 0 {
		b.WriteString(" (" + strings.Join(identity, ", ") + ")")
	}
	if rest != "" {
		for line := range strings.SplitSeq(rest, "\n") {
			b.WriteString("\n    " + line)
		}
	}
	return b.String()
}

// countOf writes n with a noun, plural when n is not 1.
func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// cleanText makes s valid UTF-8 with no control character but tab, and line
// feeds when keepLF.
func cleanText(s string, keepLF bool) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || keepLF && r == '\n' || !unicode.IsControl(r) {
			return r
		}
		return ' '
	}, strings.ToValidUTF8(s, string(utf8.RuneError)))
}
