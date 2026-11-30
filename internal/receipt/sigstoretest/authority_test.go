package sigstoretest

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/sign"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

const (
	issuer  = "https://token.example"
	subject = "https://github.com/acme/app/.github/workflows/ci.yml@refs/heads/main"
)

var statement = []byte(`{"_type":"https://in-toto.io/Statement/v1"}`)

func newAuthority(t *testing.T) *Authority {
	t.Helper()
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// check verifies line as Rune checks a keyless receipt.
func check(t *testing.T, trust root.TrustedMaterial, line []byte, iss, sub string) error {
	t.Helper()
	var b bundle.Bundle
	if err := b.UnmarshalJSON(line); err != nil {
		t.Fatalf("not a bundle: %v", err)
	}
	v, err := verify.NewVerifier(trust,
		verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		t.Fatal(err)
	}
	id, err := verify.NewShortCertificateIdentity(iss, "", sub, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.Verify(&b, verify.NewPolicy(verify.WithoutArtifactUnsafe(), verify.WithCertificateIdentity(id)))
	return err
}

func trustOf(t *testing.T, a *Authority) root.TrustedMaterial {
	t.Helper()
	tr, err := a.TrustedRoot()
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestSignVerifies(t *testing.T) {
	a := newAuthority(t)
	line, err := a.Sign(statement, SignOptions{Issuer: issuer, Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(line), "}\n") || strings.Count(string(line), "\n") != 1 {
		t.Fatalf("not one line: %q", line)
	}
	if err := check(t, trustOf(t, a), line, issuer, subject); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := check(t, trustOf(t, a), line, issuer, subject+"x"); err == nil {
		t.Fatal("another identity verified")
	}
	// An email subject.
	line, err = a.Sign(statement, SignOptions{Issuer: issuer, Subject: "dev@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(t, trustOf(t, a), line, issuer, "dev@example.com"); err != nil {
		t.Fatalf("email identity: %v", err)
	}
}

func TestSignFixturesFail(t *testing.T) {
	a := newAuthority(t)
	for name, o := range map[string]SignOptions{
		"no certificate transparency timestamp": {Issuer: issuer, Subject: subject, NoSCT: true},
		"expired before it was logged":          {Issuer: issuer, Subject: subject, Expired: true},
	} {
		t.Run(name, func(t *testing.T) {
			line, err := a.Sign(statement, o)
			if err != nil {
				t.Fatal(err)
			}
			if err := check(t, trustOf(t, a), line, issuer, subject); err == nil {
				t.Fatal("verified")
			}
		})
	}
	other := newAuthority(t)
	line, err := other.Sign(statement, SignOptions{Issuer: issuer, Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(t, trustOf(t, a), line, issuer, subject); err == nil {
		t.Fatal("another authority's bundle verified")
	}
}

func TestSaveLoad(t *testing.T) {
	a := newAuthority(t)
	path := filepath.Join(t.TempDir(), "sigstore.json")
	if err := a.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// Signed by the loaded one, checked against the saved one's root, and back.
	line, err := loaded.Sign(statement, SignOptions{Issuer: issuer, Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(t, trustOf(t, a), line, issuer, subject); err != nil {
		t.Fatalf("loaded signs for the saved root: %v", err)
	}
	line, err = a.Sign(statement, SignOptions{Issuer: issuer, Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(t, trustOf(t, loaded), line, issuer, subject); err != nil {
		t.Fatalf("saved signs for the loaded root: %v", err)
	}

	if _, err := Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("a missing file loaded")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	for _, content := range []string{"not json", `{"root":"x"}`} {
		writeFile(t, bad, content)
		if _, err := Load(bad); err == nil {
			t.Fatalf("%q loaded", content)
		}
	}
}

func TestCARefusesTokens(t *testing.T) {
	a := newAuthority(t)
	kp, err := sign.NewEphemeralKeypair(nil)
	if err != nil {
		t.Fatal(err)
	}
	ca := a.CA()
	for name, token := range map[string]string{
		"not a JWT":         "abc",
		"claims not base64": "a.!!.b",
		"claims not JSON":   "a.bm90IGpzb24.b",
		"another audience":  "a." + base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"i","sub":"s","aud":"other"}`)) + ".",
	} {
		if _, err := ca.GetCertificate(context.Background(), kp, &sign.CertificateProviderOptions{IDToken: token}); err == nil {
			t.Errorf("%s: a certificate was issued", name)
		}
	}
	if _, err := ca.GetCertificate(context.Background(), kp, nil); err == nil {
		t.Error("no options: a certificate was issued")
	}
	if _, err := ca.GetCertificate(context.Background(), kp, &sign.CertificateProviderOptions{IDToken: Token(issuer, subject)}); err != nil {
		t.Errorf("a good token: %v", err)
	}
}

func TestLogRefusesMessageSignatures(t *testing.T) {
	a := newAuthority(t)
	kp, err := sign.NewEphemeralKeypair(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sign.Bundle(&sign.PlainData{Data: statement}, kp, sign.BundleOptions{
		CertificateProvider:        a.CA(),
		CertificateProviderOptions: &sign.CertificateProviderOptions{IDToken: Token(issuer, subject)},
		TransparencyLogs:           []sign.Transparency{a.Log()},
	})
	if err == nil {
		t.Fatal("a message signature was logged")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
