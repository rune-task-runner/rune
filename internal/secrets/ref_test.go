package secrets

import (
	"strings"
	"testing"
)

// Spec 067 contracts/providers.md: the references Rune reads, and as what.
func TestParse(t *testing.T) {
	for in, want := range map[string]Ref{
		"aws-sso:prod-deployer":                          {Provider: ProviderAWS, Path: "prod-deployer"},
		"aws-sso:me@corp.example/admin":                  {Provider: ProviderAWS, Path: "me@corp.example/admin"},
		"vault:secret/data/app#password":                 {Provider: ProviderVault, Path: "secret/data/app", Field: "password"},
		"op://Prod/db main/password":                     {Provider: ProviderOp, Path: "//Prod/db main/password"},
		"op://Prod/db/section one/password":              {Provider: ProviderOp, Path: "//Prod/db/section one/password"},
		"gcp-sm:projects/p-1/secrets/db/versions/latest": {Provider: ProviderGCP, Path: "projects/p-1/secrets/db/versions/latest"},
	} {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %+v, %v, want %+v", in, got, err, want)
		}
		if got.String() != in {
			t.Errorf("String() = %q, want %q", got.String(), in)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "is not a provider and a reference",
		"prod":                           "is not a provider and a reference",
		"aws:prod":                       `unknown provider "aws"`,
		"aws-sso:":                       "does not name an AWS profile",
		"aws-sso:--debug":                "does not name an AWS profile",
		"aws-sso:a b":                    "does not name an AWS profile",
		"vault:secret/data/app":          "a Vault path and a field",
		"vault:#password":                "a Vault path and a field",
		"vault:-address=http://evil#x":   "a Vault path and a field",
		"vault:a#b#c":                    "a Vault path and a field",
		"op:Prod/db/password":            "is not a 1Password secret reference",
		"op://Prod/password":             "is not a 1Password secret reference",
		"op://a/b/c/d/e":                 "is not a 1Password secret reference",
		"op://Prod//password":            "cannot read by name",
		"op://Prod/db/otp?attribute=otp": "cannot read by name",
		"gcp-sm:db":                      "does not name a version of a secret",
		"gcp-sm:projects/p/secrets/db":   "does not name a version of a secret",
		"gcp-sm:projects/p/secrets/db/versions/1\n": "does not name a version of a secret",
	} {
		if _, err := Parse(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) error = %v, want %q", in, err, want)
		}
	}
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{"DB_PASSWORD": true, "_x1": true, "": false, "1A": false, "A-B": false, "A=B": false, "A B": false} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v", name, got)
		}
	}
}
