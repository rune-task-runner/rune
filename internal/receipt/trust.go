package receipt

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// Identity is a trusted signer of keyless receipts (spec 062): an exact
// certificate identity, or a pattern the whole identity must match.
type Identity struct {
	Exact   string
	Pattern *regexp.Regexp
}

// ExactIdentity trusts exactly the identity s.
func ExactIdentity(s string) Identity { return Identity{Exact: s} }

// PatternIdentity trusts every identity the whole of pattern matches. A
// pattern that matched part of an identity would trust
// https://evil.example/?https://github.com/acme/ for https://github.com/acme/.
func PatternIdentity(pattern string) (Identity, error) {
	// Compiled alone first, so that an error shows the pattern as given.
	if _, err := regexp.Compile(pattern); err != nil {
		return Identity{}, err
	}
	// A pattern can compile alone and not anchored: an unterminated \Q quotes
	// the closing group.
	whole, err := regexp.Compile(`^(?:` + pattern + `)$`)
	if err != nil {
		return Identity{}, err
	}
	return Identity{Pattern: whole}, nil
}

// Matches reports whether identity is this trusted identity.
func (id Identity) Matches(identity string) bool {
	if id.Pattern != nil {
		return id.Pattern.MatchString(identity)
	}
	return identity == id.Exact
}

// Trust is who may have signed a receipt that counts: a key, or a
// certificate identity from Issuer that the Sigstore trust root Root
// vouches for. Root is needed only when Identities is not empty.
type Trust struct {
	Keys       []ed25519.PublicKey
	Identities []Identity
	Issuer     string
	Root       root.TrustedMaterial
}

func (t Trust) trusts(identity, issuer string) bool {
	return t.Issuer != "" && issuer == t.Issuer &&
		slices.ContainsFunc(t.Identities, func(id Identity) bool { return id.Matches(identity) })
}

// Signer is who signed a receipt, as the receipt claims until it is trusted:
// the key ID of a keyed receipt, or the identity and issuer of a keyless
// receipt's certificate.
type Signer struct {
	ID     string
	Issuer string
}

// bundleMediaType starts the media type of every Sigstore bundle version.
const bundleMediaType = "application/vnd.dev.sigstore.bundle"

// envelope is one receipt line read without checking its signature.
type envelope struct {
	payloadType string
	payload     []byte
	signer      Signer
	dsse        *Envelope      // a keyed receipt (spec 060)
	bundle      *bundle.Bundle // a keyless receipt (spec 062)
}

// readEnvelope reads a keyed line, a DSSE envelope, or a keyless one, a
// Sigstore bundle around a DSSE envelope, told apart by the bundle's
// mediaType.
func readEnvelope(line []byte) (envelope, error) {
	var probe struct {
		MediaType string `json:"mediaType"`
	}
	if err := json.Unmarshal(line, &probe); err != nil {
		return envelope{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if probe.MediaType == "" {
		env, payload, err := Decode(line)
		if err != nil {
			return envelope{}, err
		}
		return envelope{payloadType: env.PayloadType, payload: payload, signer: Signer{ID: env.Signatures[0].KeyID}, dsse: &env}, nil
	}
	if !strings.HasPrefix(probe.MediaType, bundleMediaType) {
		return envelope{}, fmt.Errorf("%w: media type %q", ErrMalformed, probe.MediaType)
	}
	var b bundle.Bundle
	if err := b.UnmarshalJSON(line); err != nil {
		return envelope{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	content := b.GetDsseEnvelope()
	if content == nil {
		return envelope{}, fmt.Errorf("%w: a keyless receipt holds a DSSE envelope", ErrMalformed)
	}
	vc, err := b.VerificationContent()
	if err != nil {
		return envelope{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	cert := vc.Certificate()
	if cert == nil {
		return envelope{}, fmt.Errorf("%w: a keyless receipt holds a certificate", ErrMalformed)
	}
	sum, err := certificate.SummarizeCertificate(cert)
	if err != nil {
		return envelope{}, fmt.Errorf("%w: certificate: %w", ErrMalformed, err)
	}
	// A Sigstore certificate always names the issuer of the identity; one
	// that does not could never be trusted, nor told apart from a key.
	if sum.Issuer == "" {
		return envelope{}, fmt.Errorf("%w: the certificate names no OIDC issuer", ErrMalformed)
	}
	return envelope{
		payloadType: content.GetPayloadType(),
		payload:     content.GetPayload(),
		signer:      Signer{ID: sum.SubjectAlternativeName, Issuer: sum.Issuer},
		bundle:      &b,
	}, nil
}

// check verifies e's signature. A signer t does not trust is
// ErrUnknownSigner, decided before any check, so an untrusted keyless
// receipt needs no trust root; a signature that does not verify is
// ErrBadSignature.
func (t Trust) check(e envelope) error {
	if e.bundle == nil {
		sig := e.dsse.Signatures[0]
		i := slices.IndexFunc(t.Keys, func(k ed25519.PublicKey) bool { return KeyID(k) == sig.KeyID })
		if i < 0 {
			return ErrUnknownSigner
		}
		raw, _ := base64.StdEncoding.DecodeString(sig.Sig) // checked by Decode
		if !ed25519.Verify(t.Keys[i], PAE(e.payloadType, e.payload), raw) {
			return ErrBadSignature
		}
		return nil
	}
	if !t.trusts(e.signer.ID, e.signer.Issuer) {
		return ErrUnknownSigner
	}
	if t.Root == nil {
		return fmt.Errorf("%w: no Sigstore trust root to check it against", ErrBadSignature)
	}
	// What Sigstore's own tools require by default, and what the updater
	// requires of a release: a certificate logged for transparency, the
	// signature in the log, and a time from the log or a timestamp authority
	// at which the certificate was valid.
	v, err := verify.NewVerifier(t.Root,
		verify.WithSignedCertificateTimestamps(1),
		verify.WithTransparencyLog(1),
		verify.WithObserverTimestamps(1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadSignature, err)
	}
	id, err := verify.NewShortCertificateIdentity(e.signer.Issuer, "", e.signer.ID, "")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadSignature, err)
	}
	// The statement is in the envelope, and its subject, the snapshot, is
	// judged against the revision by the caller.
	policy := verify.NewPolicy(verify.WithoutArtifactUnsafe(), verify.WithCertificateIdentity(id))
	if _, err := v.Verify(e.bundle, policy); err != nil {
		return fmt.Errorf("%w: %w", ErrBadSignature, err)
	}
	return nil
}

// Open checks a receipt line's signature against t and returns its payload
// and signer. An untrusted signer is ErrUnknownSigner, a signature that does
// not verify ErrBadSignature, a line that is not an envelope ErrMalformed.
// The signer is returned with ErrUnknownSigner and ErrBadSignature too.
func Open(line []byte, t Trust) (payload []byte, signer Signer, err error) {
	e, err := readEnvelope(line)
	if err != nil {
		return nil, Signer{}, err
	}
	if err := t.check(e); err != nil {
		return nil, e.signer, err
	}
	// Checked after the signature, which covers the type: a changed type is
	// a bad signature.
	if e.payloadType != PayloadType {
		return nil, e.signer, fmt.Errorf("%w: payload type %q", ErrMalformed, e.payloadType)
	}
	return e.payload, e.signer, nil
}
