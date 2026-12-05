package ast

import "testing"

func affectedTask(attr *Attribute, params ...string) *Task {
	t := &Task{Name: "test", Attributes: []*Attribute{attr}}
	for _, p := range params {
		t.Params = append(t.Params, &Param{Name: p})
	}
	return t
}

// Spec 065 FR-017, FR-027: (*Task).Affected reads [affected] only as the
// analyzer accepts it, so the selection never uses half a configuration.
func TestTaskAffected(t *testing.T) {
	bare := &Attribute{Kind: AttrAffected}
	goPkgs := &Attribute{Kind: AttrAffected, Str: "go", Allow: []*AllowPredicate{arg("packages", "pkgs")}}
	cases := []struct {
		name string
		task *Task
		want *AffectedSpec
	}{
		{"none", &Task{Name: "test"}, nil},
		{"bare", affectedTask(bare), &AffectedSpec{}},
		{"go", affectedTask(goPkgs, "pkgs"), &AffectedSpec{Adapter: "go", Packages: "pkgs"}},
		{"go without packages", affectedTask(&Attribute{Kind: AttrAffected, Str: "go"}, "pkgs"), nil},
		{"unknown adapter", affectedTask(&Attribute{Kind: AttrAffected, Str: "rust", Allow: []*AllowPredicate{arg("packages", "pkgs")}}, "pkgs"), nil},
		{"not a parameter", affectedTask(goPkgs), nil},
		{"unknown argument", affectedTask(&Attribute{Kind: AttrAffected, Str: "go", Allow: []*AllowPredicate{arg("packages", "pkgs"), arg("x", "y")}}, "pkgs"), nil},
		{"packages twice", affectedTask(&Attribute{Kind: AttrAffected, Str: "go", Allow: []*AllowPredicate{arg("packages", "pkgs"), arg("packages", "pkgs")}}, "pkgs"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.task.Affected()
			switch {
			case got == nil && c.want == nil:
			case got == nil || c.want == nil || *got != *c.want:
				t.Errorf("Affected() = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestFormatAffected(t *testing.T) {
	if got := FormatAffected(&Attribute{Kind: AttrAffected}); got != "[affected]" {
		t.Errorf("bare = %q", got)
	}
	a := &Attribute{Kind: AttrAffected, Str: "go", Allow: []*AllowPredicate{arg("packages", "pkgs")}}
	if got := FormatAffected(a); got != `[affected("go", packages="pkgs")]` {
		t.Errorf("go = %q", got)
	}
}
