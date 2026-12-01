package problems

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// The stylish formatter's message line: LINE:COL, the severity, the message
// and the rule id, separated by two or more spaces (research R13).
var (
	eslintMessageRE = regexp.MustCompile(`^\s+(\d+):(\d+)\s+(error|warning)\s+(.*)$`)
	eslintRuleRE    = regexp.MustCompile(`^(.*\S)\s{2,}(\S+)$`)
	eslintSummaryRE = regexp.MustCompile(`^(✖ )?\d+ problems? \(`)
)

const eslintNoJSON = `no ESLint JSON was found on stdout; run eslint with --format json, or remove format="json"`

// eslintAdapter reads ESLint's stylish text and, with format="json", the
// output of --format json.
type eslintAdapter struct {
	r    *Run
	json bool
	file [2]string // the file of each stream's stylish messages
}

func newESLintAdapter(r *Run) *eslintAdapter {
	return &eslintAdapter{r: r, json: r.spec.Format == "json"}
}

func (a *eslintAdapter) line(stream int, text string) {
	if m := eslintMessageRE.FindStringSubmatch(text); m != nil {
		if a.file[stream] == "" {
			return
		}
		msg, rule := strings.TrimSpace(m[4]), ""
		if r := eslintRuleRE.FindStringSubmatch(msg); r != nil {
			msg, rule = r[1], r[2]
		}
		a.add(a.file[stream], atoi(m[1]), atoi(m[2]), m[3], msg, rule)
		return
	}
	switch {
	case text == "", text[0] == ' ', text[0] == '\t', eslintSummaryRE.MatchString(text):
	default:
		a.file[stream] = text
	}
}

// add adds a message. A line or column of 0 is no location: ESLint prints
// 0:0 for a file it ignored.
func (a *eslintAdapter) add(file string, line, column int, severity, msg, rule string) {
	p := Problem{Severity: severity, Message: capMessage(msg), Code: rule, File: a.r.paths.publish(file, a.r.env.Dir)}
	if line > 0 {
		p.Line = line
		p.Column = max(column, 0)
	}
	a.r.add(p)
}

// eslintFile is one file of --format json.
type eslintFile struct {
	FilePath string `json:"filePath"`
	Messages []struct {
		RuleID   string `json:"ruleId"`
		Severity int    `json:"severity"`
		Message  string `json:"message"`
		Line     int    `json:"line"`
		Column   int    `json:"column"`
	} `json:"messages"`
}

func (a *eslintAdapter) finish(doc []byte, cut bool) {
	if !a.json {
		return
	}
	start, ok := documentStart(doc, '[')
	if !ok {
		a.r.warn(eslintNoJSON)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(doc[start:]))
	err := walkArray(dec, func() error {
		var f eslintFile
		if err := dec.Decode(&f); err != nil {
			return err
		}
		for _, m := range f.Messages {
			severity := SeverityWarning
			if m.Severity == 2 {
				severity = SeverityError
			}
			// Masked again: a secret escaped in the JSON was not masked.
			mask := a.r.env.Mask
			a.add(mask(f.FilePath), m.Line, m.Column, severity, mask(m.Message), mask(m.RuleID))
		}
		return nil
	})
	if err != nil {
		a.r.warn(documentWarning("ESLint JSON", err, cut))
	}
}

// documentStart finds the first line of doc that starts with open, after
// whatever a wrapper such as npm run printed first.
func documentStart(doc []byte, open byte) (int, bool) {
	for i := 0; i < len(doc); {
		line := doc[i:]
		if j := bytes.IndexByte(line, '\n'); j >= 0 {
			line = line[:j+1]
		}
		if trimmed := bytes.TrimLeft(line, " \t\r"); len(trimmed) > 0 && trimmed[0] == open {
			return i + len(line) - len(trimmed), true
		}
		i += len(line)
	}
	return 0, false
}

// walkArray reads the opening bracket of a JSON array, calls each for every
// element while there is one, and reads the closing bracket.
func walkArray(dec *json.Decoder, each func() error) error {
	if tok, err := dec.Token(); err != nil {
		return err
	} else if tok != json.Delim('[') {
		return fmt.Errorf("found %v where an array starts", tok)
	}
	for dec.More() {
		if err := each(); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

// documentWarning says why a document was not read to its end.
func documentWarning(what string, err error, cut bool) string {
	if cut {
		return fmt.Sprintf("the %s passed %d bytes; problems after that point are not listed", what, maxDocumentBytes)
	}
	return fmt.Sprintf("the output is not %s: %v", what, err)
}
