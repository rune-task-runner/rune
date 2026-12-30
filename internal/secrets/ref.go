// Package secrets fetches the credentials that the [secret] attributes of a
// task name (spec 067). It runs the provider's own command-line tool, with the
// session its user signed in to, and keeps nothing: the values belong to one
// run of one task.
//
// Nothing a provider printed is ever part of an error.
package secrets

import (
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"
)

// The providers a reference can name.
const (
	ProviderAWS   = "aws-sso"
	ProviderVault = "vault"
	ProviderOp    = "op"
	ProviderGCP   = "gcp-sm"
)

// AWSProfile is the variable that stands for the AWS credentials in a
// Runefile. A body never gets it.
const AWSProfile = "AWS_PROFILE"

// AgentRunVariable marks the bodies of an agent's run. No secret can take its
// place: a rune such a body starts would take itself for a person's.
const AgentRunVariable = "RUNE_AGENT_RUN"

// Ref is a parsed reference: where a secret is, not the secret.
type Ref struct {
	Provider string
	Path     string // what follows the provider, without a Vault field
	Field    string // Vault only
}

// String is the reference as it was written.
func (r Ref) String() string {
	if r.Field != "" {
		return r.Provider + ":" + r.Path + "#" + r.Field
	}
	return r.Provider + ":" + r.Path
}

// source is what one read of the provider gives: r without its field.
func (r Ref) source() Ref {
	r.Field = ""
	return r
}

// Each part starts with a character that cannot make it an option of the
// provider's program.
var (
	pathPart  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+=,/-]*$`)
	fieldPart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	opPart    = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_. -]*$`)
	gcpPath   = regexp.MustCompile(`^projects/([A-Za-z0-9][A-Za-z0-9_.:-]*)/secrets/([A-Za-z0-9_][A-Za-z0-9_-]*)/versions/([A-Za-z0-9_][A-Za-z0-9_-]*)$`)
	envName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ValidName reports whether name can be a variable of [secret].
func ValidName(name string) bool { return envName.MatchString(name) }

// SameName reports whether a and b name one variable here: Windows ignores
// the case of a name.
func SameName(a, b string) bool {
	return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b))
}

// Parse reads a reference. The error completes `from "<reference>" `.
func Parse(s string) (Ref, error) {
	provider, path, found := strings.Cut(s, ":")
	if !found {
		return Ref{}, errors.New("is not a provider and a reference, such as vault:PATH#FIELD")
	}
	ref := Ref{Provider: provider, Path: path}
	switch provider {
	case ProviderAWS:
		if !pathPart.MatchString(path) {
			return Ref{}, errors.New("does not name an AWS profile: aws-sso:PROFILE")
		}
	case ProviderVault:
		ref.Path, ref.Field, _ = strings.Cut(path, "#")
		if !pathPart.MatchString(ref.Path) || !fieldPart.MatchString(ref.Field) {
			return Ref{}, errors.New("does not name a Vault path and a field: vault:PATH#FIELD")
		}
	case ProviderOp:
		rest, ok := strings.CutPrefix(path, "//")
		parts := strings.Split(rest, "/")
		if !ok || len(parts) < 3 || len(parts) > 4 {
			return Ref{}, errors.New("is not a 1Password secret reference: op://VAULT/ITEM/[SECTION/]FIELD")
		}
		for _, part := range parts {
			if !opPart.MatchString(part) {
				return Ref{}, errors.New("has a part 1Password cannot read by name; use its ID: op://VAULT/ITEM/[SECTION/]FIELD")
			}
		}
	case ProviderGCP:
		if !gcpPath.MatchString(path) {
			return Ref{}, errors.New("does not name a version of a secret: gcp-sm:projects/PROJECT/secrets/SECRET/versions/VERSION")
		}
	default:
		return Ref{}, fmt.Errorf("names an unknown provider %q (expected %s, %s, %s or %s)", provider, ProviderAWS, ProviderVault, ProviderOp, ProviderGCP)
	}
	return ref, nil
}
