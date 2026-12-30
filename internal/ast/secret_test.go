package ast

import (
	"slices"
	"testing"
)

func TestTaskSecrets(t *testing.T) {
	from := func(v string) []*AllowPredicate { return []*AllowPredicate{{Name: "from", Value: v}} }
	task := &Task{Attributes: []*Attribute{
		{Kind: AttrSecret, Str: "A", Allow: from("op://a/b/c")},
		{Kind: AttrEnv, Str: "E", Str2: "1"},
		{Kind: AttrSecret, Str: "NO_FROM", Allow: []*AllowPredicate{{Name: "form", Value: "x"}}},
		{Kind: AttrSecret, Allow: from("no name")},
		{Kind: AttrSecret, Str: "B", Allow: append(from("vault:p#f"), from("second")...)},
	}}
	want := []SecretSpec{{"A", "op://a/b/c"}, {"B", "vault:p#f"}}
	if got := task.Secrets(); !slices.Equal(got, want) {
		t.Errorf("Secrets() = %+v, want %+v", got, want)
	}
	if got := (&Task{}).Secrets(); got != nil {
		t.Errorf("without [secret]: %+v", got)
	}
}
