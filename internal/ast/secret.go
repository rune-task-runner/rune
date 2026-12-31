package ast

// SecretSpec is one [secret] of a task: the variable its body gets, and the
// reference of what a provider returns for it (spec 067). Neither is a
// secret.
type SecretSpec struct {
	Name string
	From string
}

// Secrets returns the task's [secret] attributes in source order, without
// those that lack a name or a reference, which the analyzer rejects.
func (t *Task) Secrets() []SecretSpec {
	var specs []SecretSpec
	for _, a := range t.Attributes {
		if a.Kind != AttrSecret || a.Str == "" {
			continue
		}
		for _, arg := range a.Allow {
			if arg.Name == "from" {
				specs = append(specs, SecretSpec{Name: a.Str, From: arg.Value})
				break
			}
		}
	}
	return specs
}
