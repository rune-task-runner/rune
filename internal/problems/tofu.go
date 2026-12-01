package problems

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// The forms tofu validate prints (research R15), after colours and the box
// around each diagnostic are removed.
var (
	tofuHeadRE   = regexp.MustCompile(`^(Error|Warning): (.*)$`)
	tofuOnRE     = regexp.MustCompile(`^\s+on (.+?) line (\d+)(?:, in .*)?:$`)
	tofuSourceRE = regexp.MustCompile(`^\s+\d+:`)
)

const tofuNoJSON = `no tofu validate -json output was found on stdout; run tofu validate with -json, or remove format="json"`

// tofuAdapter reads tofu validate's text and, with format="json", the
// output of tofu validate -json.
type tofuAdapter struct {
	r       *Run
	json    bool
	streams [2]tofuStream
}

// tofuStream is the diagnostic being read in one stream.
type tofuStream struct {
	cur    *Problem
	detail strings.Builder
	blank  bool // an empty line came since the last detail line
}

func newTofuAdapter(r *Run) *tofuAdapter { return &tofuAdapter{r: r, json: r.spec.Format == "json"} }

// unbox removes the box tofu draws around a diagnostic: ╷ opens it, │
// starts each of its lines and ╵ closes it.
func unbox(text string) (line string, open, closed bool) {
	switch {
	case strings.HasPrefix(text, "╷"):
		return "", true, false
	case strings.HasPrefix(text, "╵"):
		return "", false, true
	}
	if rest, ok := strings.CutPrefix(text, "│"); ok {
		return strings.TrimPrefix(rest, " "), false, false
	}
	return text, false, false
}

func (a *tofuAdapter) line(stream int, text string) {
	s := &a.streams[stream]
	line, open, closed := unbox(text)
	switch {
	case open:
		return
	case closed:
		a.flush(s)
		return
	}
	if m := tofuHeadRE.FindStringSubmatch(line); m != nil {
		a.flush(s)
		sev := SeverityError
		if m[1] == "Warning" {
			sev = SeverityWarning
		}
		s.cur = &Problem{Severity: sev, Message: m[2]}
		return
	}
	if s.cur == nil {
		return
	}
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(line, "Success! "):
		a.flush(s)
	case s.cur.File == "" && tofuOnRE.MatchString(line):
		m := tofuOnRE.FindStringSubmatch(line)
		s.cur.File, s.cur.Line = a.r.paths.publish(m[1], a.r.env.Dir), atoi(m[2])
	case trimmed == "":
		s.blank = true
	case tofuSourceRE.MatchString(line), strings.HasPrefix(trimmed, "├"), strings.HasPrefix(trimmed, "│"):
		// Source lines and the values under them.
	default:
		// tofu wraps a paragraph at the terminal's width: the breaks are
		// not part of the message, the empty lines between paragraphs are.
		// Past the bound nothing is added, not even a separator.
		if s.detail.Len() < maxMessageBytes {
			switch {
			case s.detail.Len() == 0:
			case s.blank:
				s.detail.WriteByte('\n')
			default:
				s.detail.WriteByte(' ')
			}
			s.detail.WriteString(trimmed)
		}
		s.blank = false
	}
}

func (a *tofuAdapter) flush(s *tofuStream) {
	if s.cur == nil {
		return
	}
	if s.detail.Len() > 0 {
		s.cur.Message += ": " + s.detail.String()
	}
	s.cur.Message = capMessage(s.cur.Message)
	a.r.add(*s.cur)
	s.cur, s.blank = nil, false
	s.detail.Reset()
}

// tofuDiagnostic is one diagnostic of tofu validate -json.
type tofuDiagnostic struct {
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Detail   string `json:"detail"`
	Range    *struct {
		Filename string `json:"filename"`
		Start    struct {
			Line   int `json:"line"`
			Column int `json:"column"`
		} `json:"start"`
	} `json:"range"`
}

func (a *tofuAdapter) finish(doc []byte, cut bool) {
	for i := range a.streams {
		a.flush(&a.streams[i])
	}
	if !a.json {
		return
	}
	start, ok := documentStart(doc, '{')
	if !ok {
		a.r.warn(tofuNoJSON)
		return
	}
	// Masked again: a secret escaped in the JSON was not masked.
	mask := a.r.env.Mask
	version, diags, more, err := readTofuJSON(doc[start:])
	if version == "" && err != nil {
		// Broken before its version: what is wrong is the document.
		a.r.warn(documentWarning("tofu validate -json output", err, cut))
		return
	}
	if major, _, _ := strings.Cut(version, "."); major != "1" {
		a.r.warn(fmt.Sprintf("tofu validate -json format_version %q is not supported (Rune reads 1.x)", mask(version)))
		return
	}
	for _, d := range diags {
		p := Problem{Severity: SeverityError, Message: mask(d.Summary)}
		if d.Severity == "warning" {
			p.Severity = SeverityWarning
		}
		if d.Detail != "" {
			p.Message += ": " + mask(d.Detail)
		}
		p.Message = capMessage(p.Message)
		if d.Range != nil {
			p.File = a.r.paths.publish(mask(d.Range.Filename), a.r.env.Dir)
			p.Line, p.Column = d.Range.Start.Line, d.Range.Start.Column
		}
		a.r.add(p)
	}
	for range more {
		a.r.overflow()
	}
	if err != nil {
		a.r.warn(documentWarning("tofu validate -json output", err, cut))
	}
}

// readTofuJSON reads the format version and the diagnostics of the object,
// keeping at most maxProblems of them and counting the rest. It returns what
// it read before an error.
func readTofuJSON(doc []byte) (version string, diags []tofuDiagnostic, more int, err error) {
	dec := json.NewDecoder(bytes.NewReader(doc))
	if tok, err := dec.Token(); err != nil {
		return "", nil, 0, err
	} else if tok != json.Delim('{') {
		return "", nil, 0, fmt.Errorf("found %v where an object starts", tok)
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return version, diags, more, err
		}
		switch tok {
		case "format_version":
			err = dec.Decode(&version)
		case "diagnostics":
			err = walkArray(dec, func() error {
				var d tofuDiagnostic
				if err := dec.Decode(&d); err != nil {
					return err
				}
				if len(diags) < maxProblems {
					diags = append(diags, d)
				} else {
					more++
				}
				return nil
			})
		default:
			var skip json.RawMessage
			err = dec.Decode(&skip)
		}
		if err != nil {
			return version, diags, more, err
		}
	}
	_, err = dec.Token()
	return version, diags, more, err
}
