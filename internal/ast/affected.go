package ast

import (
	"fmt"

	"github.com/rune-task-runner/rune/internal/token"
)

// AffectedAdapterGo is the one adapter of [affected] (spec 065): it narrows
// the Go packages the task's run receives.
const AffectedAdapterGo = "go"

// AffectedSuffix ends the name of a task's [affected] tool: test gets
// test__affected.
const AffectedSuffix = "__affected"

// AffectedSpec is what [affected] says about a task (spec 065).
type AffectedSpec struct {
	Adapter  string // "" or "go"
	Packages string // the parameter that holds the package patterns (go only)
}

// Affected returns the task's [affected], or nil when it has none, and when
// the attribute is one the analyzer rejects, so a selection never runs with
// half a configuration.
func (t *Task) Affected() *AffectedSpec {
	a := t.Attr(AttrAffected)
	if a == nil {
		return nil
	}
	if a.StrSp == (token.Span{}) && a.Str == "" && len(a.Allow) == 0 {
		return &AffectedSpec{}
	}
	if a.Str != AffectedAdapterGo || len(a.Allow) != 1 || a.Allow[0].Name != "packages" {
		return nil
	}
	name := a.Allow[0].Value
	for _, p := range t.Params {
		if p.Name == name {
			return &AffectedSpec{Adapter: AffectedAdapterGo, Packages: name}
		}
	}
	return nil
}

// FormatAffected writes [affected] as the formatter does.
func FormatAffected(a *Attribute) string {
	if a.Str == "" && a.StrSp == (token.Span{}) && len(a.Allow) == 0 {
		return "[" + a.Kind + "]"
	}
	return fmt.Sprintf("[%s(%s)]", a.Kind, FormatProblems(a))
}
