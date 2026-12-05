// Package affected selects the work a change can reach (spec 065): it reads
// the change from Git, matches it against the inputs each task declares,
// decides which named tasks run and why, narrows the packages of a Go task,
// and reports the selection. It does not run anything: the caller describes
// the tasks with plain values and runs what it selects.
package affected

import (
	"fmt"
	"strings"
)

// Reason codes (contracts/report.md). Each is stable: JSON, tests and the
// docs name them.
const (
	// A candidate runs.
	CodeInput        = "input"
	CodeNoInputs     = "no-inputs"
	CodeInputsError  = "inputs-error"
	CodeOutsideInput = "outside-input"
	CodeIgnoredInput = "ignored-input"

	// Every candidate runs.
	CodeRunefile       = "runefile"
	CodeNoRepository   = "no-repository"
	CodeNoGit          = "no-git"
	CodeNoCommit       = "no-commit"
	CodeBaseUnresolved = "base-unresolved"
	CodeShallow        = "shallow"
	CodeNoMergeBase    = "no-merge-base"
	CodeHiddenChanges  = "hidden-changes"
	CodeGitFailed      = "git-failed"

	// A candidate is skipped.
	CodeNoChange         = "no-change"
	CodeNoInputChanged   = "no-input-changed"
	CodeNoPackageInScope = "no-package-in-scope"

	// A Go candidate runs its whole scope.
	CodeGoPrerequisite = "go-prerequisite"
	CodeGoModuleFile   = "go-module-file"
	CodeGoScope        = "go-scope"
	CodeGoMetadata     = "go-metadata"
	CodeGoOtherModule  = "go-other-module"
	CodeGoUnmapped     = "go-unmapped"
	CodeGoRemoved      = "go-removed"
	CodeGoPolicy       = "go-policy"

	// Why a package runs.
	CodeChanged     = "changed"
	CodeImports     = "imports"
	CodeTestsImport = "tests-import"
)

// Reason is why a candidate, or a package, runs or is skipped.
type Reason struct {
	Code    string `json:"code"`
	Path    string `json:"path,omitempty"`
	Pattern string `json:"pattern,omitempty"`
	Via     string `json:"via,omitempty"`
	Package string `json:"package,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// Text is the reason in words, as the terminal shows it.
func (r Reason) Text() string {
	var s string
	switch r.Code {
	case CodeInput:
		s = fmt.Sprintf("%s matches %s", quotePath(r.Path), r.Pattern)
	case CodeNoInputs:
		s = "declares no inputs"
	case CodeInputsError:
		s = "its inputs cannot be evaluated"
	case CodeOutsideInput:
		s = "an input reaches outside the project"
	case CodeIgnoredInput:
		s = "an input is ignored by git, so its changes cannot be seen"
	case CodeRunefile:
		s = fmt.Sprintf("%s changed", quotePath(r.Path))
	case CodeNoRepository:
		s = "the project is not in a git repository"
	case CodeNoGit:
		s = "git is not installed"
	case CodeNoCommit:
		s = "the repository has no commit yet"
	case CodeBaseUnresolved:
		s = "the base names no commit"
	case CodeShallow:
		s = "the history is too shallow to find where the base and HEAD diverged; fetch more of it"
	case CodeNoMergeBase:
		s = "the base and HEAD have no common ancestor"
	case CodeHiddenChanges:
		s = "the index marks files assume-unchanged or skip-worktree, so git does not report their changes"
	case CodeGitFailed:
		s = "the changes could not be read from git"
	case CodeNoChange:
		s = "no file changed"
	case CodeNoInputChanged:
		s = "no input changed"
	case CodeNoPackageInScope:
		s = "the change reaches no package in its scope"
	case CodeGoPrerequisite:
		s = "a task its run includes is affected, so every package runs"
	case CodeGoModuleFile:
		s = fmt.Sprintf("%s changed, so every package runs", quotePath(r.Path))
	case CodeGoScope:
		s = "its package parameter does not hold package patterns"
	case CodeGoMetadata:
		s = "the package metadata could not be read"
	case CodeGoOtherModule:
		s = "its scope names a package outside the main modules"
	case CodeGoUnmapped:
		s = fmt.Sprintf("%s belongs to no package", quotePath(r.Path))
	case CodeGoRemoved:
		s = fmt.Sprintf("%s was removed with its package", quotePath(r.Path))
	case CodeGoPolicy:
		s = "the task's agent value rules do not allow the narrowed packages"
	case CodeChanged:
		s = "changed: " + quotePath(r.Path)
	case CodeImports:
		s = "imports " + r.Package
	case CodeTestsImport:
		s = "tests import " + r.Package
	default:
		s = r.Code
	}
	if r.Via != "" {
		s += " (through " + r.Via + ")"
	}
	if r.Detail != "" {
		s += ": " + firstLine(r.Detail)
	}
	return s
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
