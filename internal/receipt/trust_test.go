package receipt

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/root"

	"github.com/rune-task-runner/rune/internal/receipt/sigstoretest"
)

const (
	ghIssuer = "https://token.actions.githubusercontent.com"
	ghMain   = "https://github.com/acme/app/.github/workflows/ci.yml@refs/heads/main"
)

func TestIdentityMatches(t *testing.T) {
	exact := ExactIdentity("a")
	if !exact.Matches("a") || exact.Matches("ab") || exact.Matches("") {
		t.Fatal("an exact identity matches only itself")
	}
	p, err := PatternIdentity(`https://github\.com/acme/app/.*`)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Matches(ghMain) {
		t.Fatal("the pattern does not match the identity")
	}
	// The pattern must match the whole identity (research R7).
	if p.Matches("https://evil.example/?" + ghMain) {
		t.Fatal("a pattern matched part of an identity")
	}
	if _, err := PatternIdentity("("); err == nil || bytes.Contains([]byte(err.Error()), []byte("^(?:")) {
		t.Fatalf("a bad pattern: err = %v, want the pattern's own error", err)
	}
	// Compiles alone, but its \Q swallows the anchoring group: an error, not
	// a panic.
	if _, err := PatternIdentity(`\Qhttps://github.com/acme/`); err == nil {
		t.Fatal("an unterminated \\Q pattern was accepted")
	}
}

func TestTrustTrusts(t *testing.T) {
	tr := Trust{Identities: []Identity{ExactIdentity(ghMain)}, Issuer: ghIssuer}
	if !tr.trusts(ghMain, ghIssuer) {
		t.Fatal("trusted identity and issuer refused")
	}
	if tr.trusts(ghMain, "https://other.example") || tr.trusts(ghMain+"x", ghIssuer) {
		t.Fatal("another issuer or identity trusted")
	}
	if (Trust{}).trusts(ghMain, ghIssuer) || (Trust{}).trusts("", "") {
		t.Fatal("no identities trusts nothing")
	}
}

// statementOf is the statement of a passing receipt of task.
func statementOf(t *testing.T, task string) []byte {
	t.Helper()
	r := passing("r-"+task, t0)
	r.Task = task
	st, err := Statement(r)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// keyless signs statement with the test authority for identity and issuer.
func keyless(t *testing.T, a *sigstoretest.Authority, statement []byte, o sigstoretest.SignOptions) []byte {
	t.Helper()
	line, err := a.Sign(statement, o)
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func authority(t *testing.T) (*sigstoretest.Authority, root.TrustedMaterial) {
	t.Helper()
	a, err := sigstoretest.New()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := a.TrustedRoot()
	if err != nil {
		t.Fatal(err)
	}
	return a, tr
}

// editBundle changes the JSON of a bundle line and encodes it again.
func editBundle(t *testing.T, line []byte, change func(map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func dsseOf(m map[string]any) map[string]any { return m["dsseEnvelope"].(map[string]any) }

func material(m map[string]any) map[string]any { return m["verificationMaterial"].(map[string]any) }

func TestReadEnvelope(t *testing.T) {
	key := testKey(t, 1)
	keyed, err := Sign(key, []byte(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	e, err := readEnvelope(keyed)
	if err != nil || e.payloadType != PayloadType || string(e.payload) != `{"a":1}` ||
		e.signer != (Signer{ID: KeyID(key.Public().(ed25519.PublicKey))}) || e.bundle != nil {
		t.Fatalf("keyed: %+v, %v", e, err)
	}

	a, _ := authority(t)
	st := statementOf(t, "test")
	line := keyless(t, a, st, sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain})
	e, err = readEnvelope(line)
	if err != nil || e.payloadType != PayloadType || string(e.payload) != string(st) ||
		e.signer != (Signer{ID: ghMain, Issuer: ghIssuer}) || e.bundle == nil {
		t.Fatalf("keyless: %+v, %v", e, err)
	}

	for name, bad := range map[string][]byte{
		"not json":            []byte("nope"),
		"another media type":  editBundle(t, line, func(m map[string]any) { m["mediaType"] = "text/plain" }),
		"not a valid bundle":  editBundle(t, line, func(m map[string]any) { delete(m, "verificationMaterial") }),
		"a message signature": messageSignatureBundle(t, line),
		// Every Sigstore certificate names its issuer; without one the
		// receipt could be neither trusted nor reported as keyless.
		"no issuer": keyless(t, a, st, sigstoretest.SignOptions{Subject: ghMain}),
		"no certificate": editBundle(t, line, func(m map[string]any) {
			material(m)["publicKey"] = map[string]any{"hint": "x"}
			delete(material(m), "certificate")
		}),
	} {
		if _, err := readEnvelope(bad); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: err = %v, want ErrMalformed", name, err)
		}
	}
}

// messageSignatureBundle replaces a bundle's DSSE envelope with a message
// signature: a valid bundle, but not a receipt.
func messageSignatureBundle(t *testing.T, line []byte) []byte {
	t.Helper()
	return editBundle(t, line, func(m map[string]any) {
		delete(m, "dsseEnvelope")
		m["messageSignature"] = map[string]any{
			"messageDigest": map[string]any{"algorithm": "SHA2_256", "digest": base64.StdEncoding.EncodeToString(make([]byte, 32))},
			"signature":     base64.StdEncoding.EncodeToString([]byte("sig")),
		}
	})
}

func TestOpenKeyless(t *testing.T) {
	a, trust := authority(t)
	statement := statementOf(t, "test")
	good := keyless(t, a, statement, sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain})
	trusted := Trust{Identities: []Identity{ExactIdentity(ghMain)}, Issuer: ghIssuer, Root: trust}

	payload, signer, err := Open(good, trusted)
	if err != nil || string(payload) != string(statement) || signer != (Signer{ID: ghMain, Issuer: ghIssuer}) {
		t.Fatalf("trusted: %q %+v %v", payload, signer, err)
	}

	// Untrusted: decided from the certificate alone, so no root is needed.
	pattern, _ := PatternIdentity(`https://github\.com/acme`)
	for name, tr := range map[string]Trust{
		"nothing trusted":   {},
		"only keys":         {Keys: []ed25519.PublicKey{testKey(t, 1).Public().(ed25519.PublicKey)}},
		"another identity":  {Identities: []Identity{ExactIdentity(ghMain + "x")}, Issuer: ghIssuer},
		"another issuer":    {Identities: []Identity{ExactIdentity(ghMain)}, Issuer: "https://other.example"},
		"a partial pattern": {Identities: []Identity{pattern}, Issuer: ghIssuer},
	} {
		_, signer, err := Open(good, tr)
		if !errors.Is(err, ErrUnknownSigner) || signer.ID != ghMain || signer.Issuer != ghIssuer {
			t.Errorf("%s: %+v, err = %v, want ErrUnknownSigner with the claimed identity", name, signer, err)
		}
	}

	other, _ := authority(t)
	otherLine := keyless(t, other, statement, sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain})
	differentContent := keyless(t, a, statementOf(t, "lint"), sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain})
	for name, bad := range map[string][]byte{
		"changed payload": editBundle(t, good, func(m map[string]any) {
			dsseOf(m)["payload"] = base64.StdEncoding.EncodeToString(statementOf(t, "tESt"))
		}),
		"changed signature": editBundle(t, good, func(m map[string]any) {
			sig := dsseOf(m)["signatures"].([]any)[0].(map[string]any)
			sig["sig"] = flip(sig["sig"].(string))
		}),
		"no certificate transparency timestamp": keyless(t, a, statement, sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain, NoSCT: true}),
		"another authority":                     otherLine,
		"no log entry": editBundle(t, good, func(m map[string]any) {
			delete(material(m), "tlogEntries")
		}),
		"the log entry of other content": editBundle(t, good, func(m map[string]any) {
			var o map[string]any
			_ = json.Unmarshal(differentContent, &o)
			material(m)["tlogEntries"] = material(o)["tlogEntries"]
		}),
		"signed after the certificate expired": keyless(t, a, statement, sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain, Expired: true}),
	} {
		_, _, err := Open(bad, trusted)
		switch {
		case errors.Is(err, ErrBadSignature):
		default:
			t.Errorf("%s: err = %v, want ErrBadSignature", name, err)
		}
	}

	// A trusted identity with no root to check against is never trusted.
	if _, _, err := Open(good, Trust{Identities: trusted.Identities, Issuer: ghIssuer}); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("no root: err = %v, want ErrBadSignature", err)
	}
}

func TestOpenKeyedWithIdentitiesOnly(t *testing.T) {
	line, err := Sign(testKey(t, 1), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_, trust := authority(t)
	tr := Trust{Identities: []Identity{ExactIdentity(ghMain)}, Issuer: ghIssuer, Root: trust}
	if _, _, err := Open(line, tr); !errors.Is(err, ErrUnknownSigner) {
		t.Fatalf("err = %v, want ErrUnknownSigner", err)
	}
}

// refusal is a keyless receipt that must not count, the trust it is judged
// with, and the reason it gets.
type refusal struct {
	line   []byte
	trust  Trust
	reason string
}

// keylessTrust trusts the GitHub identity of main from the authority's root.
func keylessTrust(trust root.TrustedMaterial) Trust {
	return Trust{Identities: []Identity{ExactIdentity(ghMain)}, Issuer: ghIssuer, Root: trust}
}

// keylessRefusals are the ten adversarial fixtures of spec 062 SC-002 for a
// receipt r that would otherwise count.
func keylessRefusals(t *testing.T, r Receipt) map[string]refusal {
	t.Helper()
	a, tr := authority(t)
	other, _ := authority(t)
	st, err := Statement(r)
	if err != nil {
		t.Fatal(err)
	}
	changed := r
	changed.ID = r.ID + "-changed"
	changedSt, err := Statement(changed)
	if err != nil {
		t.Fatal(err)
	}
	opts := sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain}
	good := keyless(t, a, st, opts)
	trusted := keylessTrust(tr)
	pattern, _ := PatternIdentity(`https://github\.com/acme`)
	withOpts := func(change func(*sigstoretest.SignOptions)) []byte {
		o := opts
		change(&o)
		return keyless(t, a, st, o)
	}
	otherContent := keyless(t, a, changedSt, opts)
	return map[string]refusal{
		"untrusted identity": {good, Trust{Identities: []Identity{ExactIdentity(ghMain + "x")}, Issuer: ghIssuer, Root: tr}, ReasonUnknownSigner},
		"other issuer":       {good, Trust{Identities: trusted.Identities, Issuer: "https://other.example", Root: tr}, ReasonUnknownSigner},
		"partial pattern":    {good, Trust{Identities: []Identity{pattern}, Issuer: ghIssuer, Root: tr}, ReasonUnknownSigner},
		"changed statement": {editBundle(t, good, func(m map[string]any) {
			dsseOf(m)["payload"] = base64.StdEncoding.EncodeToString(changedSt)
		}), trusted, ReasonBadSignature},
		"changed signature": {editBundle(t, good, func(m map[string]any) {
			sig := dsseOf(m)["signatures"].([]any)[0].(map[string]any)
			sig["sig"] = flip(sig["sig"].(string))
		}), trusted, ReasonBadSignature},
		"another authority": {keyless(t, other, st, opts), trusted, ReasonBadSignature},
		"no log entry": {editBundle(t, good, func(m map[string]any) {
			delete(material(m), "tlogEntries")
		}), trusted, ReasonBadSignature},
		"log entry for other content": {editBundle(t, good, func(m map[string]any) {
			var o map[string]any
			_ = json.Unmarshal(otherContent, &o)
			material(m)["tlogEntries"] = material(o)["tlogEntries"]
		}), trusted, ReasonBadSignature},
		"no certificate transparency timestamp": {withOpts(func(o *sigstoretest.SignOptions) { o.NoSCT = true }), trusted, ReasonBadSignature},
		"signed after the certificate expired":  {withOpts(func(o *sigstoretest.SignOptions) { o.Expired = true }), trusted, ReasonBadSignature},
	}
}
