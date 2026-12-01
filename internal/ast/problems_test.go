package ast

import (
	"slices"
	"testing"
)

// Spec 063: the adapters and their formats, as data-model.md lists them.
func TestProblemAdapters(t *testing.T) {
	want := map[string]struct {
		formats []string
		report  bool
	}{
		"go":     {[]string{"text", "json"}, false},
		"tsc":    {[]string{"text"}, false},
		"eslint": {[]string{"text", "json"}, false},
		"pytest": {[]string{"text"}, true},
		"tofu":   {[]string{"text", "json"}, false},
	}
	if len(ProblemAdapters) != len(want) {
		t.Fatalf("ProblemAdapters has %d adapters, want %d", len(ProblemAdapters), len(want))
	}
	for _, a := range ProblemAdapters {
		w, ok := want[a.Name]
		if !ok || !slices.Equal(a.Formats, w.formats) || a.Report != w.report {
			t.Errorf("adapter %+v, want %+v", a, w)
		}
		if got, ok := ProblemAdapterNamed(a.Name); !ok || got.Name != a.Name {
			t.Errorf("ProblemAdapterNamed(%q) = %+v, %v", a.Name, got, ok)
		}
	}
	if _, ok := ProblemAdapterNamed("ruff"); ok {
		t.Error("ProblemAdapterNamed(ruff) found an adapter")
	}
	if got := ProblemAdapterNames(); got != "go, tsc, eslint, pytest or tofu" {
		t.Errorf("ProblemAdapterNames() = %q", got)
	}
}

func problemsTask(adapter string, args ...*AllowPredicate) *Task {
	return &Task{Name: "t", Attributes: []*Attribute{{Kind: AttrProblems, Str: adapter, Allow: args}}}
}

func arg(name, value string) *AllowPredicate { return &AllowPredicate{Name: name, Value: value} }

// (*Task).Problems reads the attribute only when the analyzer would accept
// it, so an adapter never reads with half a configuration.
func TestTaskProblems(t *testing.T) {
	cases := []struct {
		name string
		task *Task
		want ProblemsSpec
		ok   bool
	}{
		{"none", &Task{Name: "t"}, ProblemsSpec{}, false},
		{"go", problemsTask("go"), ProblemsSpec{Adapter: "go", Format: "text"}, true},
		{"go json", problemsTask("go", arg("format", "json")), ProblemsSpec{Adapter: "go", Format: "json"}, true},
		{"tsc text", problemsTask("tsc", arg("format", "text")), ProblemsSpec{Adapter: "tsc", Format: "text"}, true},
		{"pytest report", problemsTask("pytest", arg("report", "build/junit.xml")), ProblemsSpec{Adapter: "pytest", Format: "text", Report: "build/junit.xml"}, true},
		{"unknown adapter", problemsTask("ruff"), ProblemsSpec{}, false},
		{"format not read", problemsTask("tsc", arg("format", "json")), ProblemsSpec{}, false},
		{"report on go", problemsTask("go", arg("report", "r.xml")), ProblemsSpec{}, false},
		{"report leaves", problemsTask("pytest", arg("report", "../r.xml")), ProblemsSpec{}, false},
		{"unknown argument", problemsTask("go", arg("style", "x")), ProblemsSpec{}, false},
		{"repeated argument", problemsTask("go", arg("format", "text"), arg("format", "json")), ProblemsSpec{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := c.task.Problems()
			if got != c.want || ok != c.ok {
				t.Errorf("Problems() = %+v, %v, want %+v, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

// FormatProblems writes the adapter, then each named argument as written.
func TestFormatProblems(t *testing.T) {
	a := &Attribute{Kind: AttrProblems, Str: "go"}
	if got := FormatProblems(a); got != `"go"` {
		t.Errorf("FormatProblems = %s", got)
	}
	a.Allow = []*AllowPredicate{arg("format", "json")}
	if got := FormatProblems(a); got != `"go", format="json"` {
		t.Errorf("FormatProblems = %s", got)
	}
}
