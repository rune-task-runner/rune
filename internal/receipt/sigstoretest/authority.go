// Package sigstoretest is a private Sigstore for tests of keyless receipts
// (spec 062): a certificate authority whose certificates carry a certificate
// transparency timestamp, and a transparency log that records DSSE entries
// with an inclusion promise and an inclusion proof. A saved authority can be
// loaded by another process, so a binary built with -tags runetest signs and
// checks against the same one.
//
// It does not import internal/receipt, so that package's own tests can use it.
package sigstoretest

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"strings"
	"time"

	ct "github.com/google/certificate-transparency-go"
	cttls "github.com/google/certificate-transparency-go/tls"
	ctx509 "github.com/google/certificate-transparency-go/x509"
	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	protorekor "github.com/sigstore/protobuf-specs/gen/pb-go/rekor/v1"
	"github.com/sigstore/rekor/pkg/generated/models"
	"github.com/sigstore/rekor/pkg/tle"
	"github.com/sigstore/rekor/pkg/types"
	"github.com/sigstore/rekor/pkg/types/dsse"
	_ "github.com/sigstore/rekor/pkg/types/dsse/v0.0.1" // registers the dsse entry version
	"github.com/sigstore/rekor/pkg/util"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/sign"
	"github.com/sigstore/sigstore/pkg/signature"
	"google.golang.org/protobuf/encoding/protojson"
)

// payloadType is the DSSE payload type of an in-toto statement.
const payloadType = "application/vnd.in-toto+json"

// Authority is a private Sigstore: a root and an intermediate certificate
// authority, a certificate transparency log and a transparency log.
type Authority struct {
	created  time.Time
	root     *x509.Certificate
	inter    *x509.Certificate
	interKey *ecdsa.PrivateKey
	ctKey    *ecdsa.PrivateKey
	logKey   *ecdsa.PrivateKey
}

// New creates an authority whose certificates and logs are valid from an
// hour ago to a day ahead.
func New() (*Authority, error) {
	a := &Authority{created: time.Now().Truncate(time.Second)}
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	rootTmpl := a.caTemplate("rune test root")
	if a.root, err = createCert(rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey); err != nil {
		return nil, err
	}
	if a.interKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		return nil, err
	}
	interTmpl := a.caTemplate("rune test intermediate")
	interTmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}
	if a.inter, err = createCert(interTmpl, a.root, &a.interKey.PublicKey, rootKey); err != nil {
		return nil, err
	}
	if a.ctKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		return nil, err
	}
	if a.logKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *Authority) start() time.Time { return a.created.Add(-time.Hour) }
func (a *Authority) end() time.Time   { return a.created.Add(24 * time.Hour) }

func (a *Authority) caTemplate(name string) *x509.Certificate {
	return &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name, Organization: []string{"rune test"}},
		NotBefore:             a.start(),
		NotAfter:              a.end(),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
}

func createCert(tmpl, parent *x509.Certificate, pub any, priv crypto.Signer) (*x509.Certificate, error) {
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, priv)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// TrustedRoot is what a verifier trusts to check this authority's bundles.
func (a *Authority) TrustedRoot() (*root.TrustedRoot, error) {
	ctLogs, err := a.logs(a.ctKey, "https://ctlog.localhost")
	if err != nil {
		return nil, err
	}
	rekorLogs, err := a.logs(a.logKey, "https://rekor.localhost")
	if err != nil {
		return nil, err
	}
	fulcio := &root.FulcioCertificateAuthority{
		Root: a.root, Intermediates: []*x509.Certificate{a.inter},
		ValidityPeriodStart: a.start(), ValidityPeriodEnd: a.end(), URI: "https://fulcio.localhost",
	}
	return root.NewTrustedRoot(root.TrustedRootMediaType01, []root.CertificateAuthority{fulcio}, ctLogs, nil, rekorLogs)
}

func (a *Authority) logs(key *ecdsa.PrivateKey, base string) (map[string]*root.TransparencyLog, error) {
	id, err := logID(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return map[string]*root.TransparencyLog{hex.EncodeToString(id): {
		BaseURL: base, ID: id, ValidityPeriodStart: a.start(), ValidityPeriodEnd: a.end(),
		HashFunc: crypto.SHA256, PublicKey: &key.PublicKey, SignatureHashFunc: crypto.SHA256,
	}}, nil
}

func logID(pub *ecdsa.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(der)
	return sum[:], nil
}

// Token is an unsigned identity token for audience sigstore that CA reads.
func Token(issuer, subject string) string {
	enc := base64.RawURLEncoding.EncodeToString
	claims, _ := json.Marshal(map[string]string{"iss": issuer, "sub": subject, "aud": "sigstore"})
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(claims) + "."
}

// claims reads the issuer and subject of a Token without checking it.
func claims(token string) (issuer, subject string, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", "", errors.New("the identity token is not a JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", fmt.Errorf("the identity token's claims: %w", err)
	}
	var c struct{ Iss, Sub, Aud string }
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", "", fmt.Errorf("the identity token's claims: %w", err)
	}
	if c.Aud != "sigstore" {
		return "", "", fmt.Errorf("the identity token is for audience %q, not sigstore", c.Aud)
	}
	return c.Iss, c.Sub, nil
}

// SignOptions shape a bundle made by Sign.
type SignOptions struct {
	Issuer, Subject string
	// NoSCT issues the certificate without a certificate transparency
	// timestamp.
	NoSCT bool
	// Expired issues a certificate that expired before the signature was
	// logged.
	Expired bool
}

type certProvider struct {
	a *Authority
	o SignOptions
}

// CA issues certificates for the issuer and subject of a Token, as Fulcio
// issues them for a verified identity token.
func (a *Authority) CA() sign.CertificateProvider { return certProvider{a: a} }

func (p certProvider) GetCertificate(_ context.Context, keypair sign.Keypair, opts *sign.CertificateProviderOptions) ([]byte, error) {
	if opts == nil {
		return nil, errors.New("no identity token")
	}
	issuer, subject, err := claims(opts.IDToken)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	notBefore, notAfter := now.Add(-time.Minute), now.Add(10*time.Minute)
	if p.o.Expired {
		notBefore, notAfter = now.Add(-30*time.Minute), now.Add(-20*time.Minute)
	}
	leaf, err := p.a.issue(issuer, subject, keypair.GetPublicKey(), notBefore, notAfter, !p.o.NoSCT)
	if err != nil {
		return nil, err
	}
	return leaf.Raw, nil
}

// issue creates a leaf certificate. Its certificate transparency timestamp
// signs the certificate body without its own extension, so the certificate
// is issued twice: once with a placeholder to obtain that body, then with
// the real timestamp.
func (a *Authority) issue(issuer, subject string, pub any, notBefore, notAfter time.Time, withSCT bool) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	if strings.Contains(subject, "://") {
		san, err := url.Parse(subject)
		if err != nil {
			return nil, err
		}
		tmpl.URIs = []*url.URL{san}
	} else {
		tmpl.EmailAddresses = []string{subject}
	}
	issuerExt := pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 1}, Value: []byte(issuer)}
	create := func(sctList []byte) (*x509.Certificate, error) {
		tmpl.ExtraExtensions = []pkix.Extension{issuerExt}
		if sctList != nil {
			ext, err := asn1.Marshal(sctList)
			if err != nil {
				return nil, err
			}
			tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, pkix.Extension{Id: asn1.ObjectIdentifier(ctx509.OIDExtensionCTSCT), Value: ext})
		}
		return createCert(tmpl, a.inter, pub, a.interKey)
	}
	if !withSCT {
		return create(nil)
	}
	placeholder, err := a.sctList(nil, notBefore)
	if err != nil {
		return nil, err
	}
	draft, err := create(placeholder)
	if err != nil {
		return nil, err
	}
	draftCT, err := ctx509.ParseCertificate(draft.Raw)
	if err != nil {
		return nil, err
	}
	tbs, err := ctx509.RemoveSCTList(draftCT.RawTBSCertificate)
	if err != nil {
		return nil, err
	}
	list, err := a.sctList(tbs, notBefore)
	if err != nil {
		return nil, err
	}
	return create(list)
}

// sctList returns a serialized one-entry timestamp list. A nil body yields an
// unsigned placeholder of the same shape.
func (a *Authority) sctList(tbs []byte, at time.Time) ([]byte, error) {
	id, err := logID(&a.ctKey.PublicKey)
	if err != nil {
		return nil, err
	}
	sct := ct.SignedCertificateTimestamp{
		SCTVersion: ct.V1,
		Timestamp:  uint64(at.UnixMilli()), //nolint:gosec // a time after 1970
		Signature: ct.DigitallySigned{
			Algorithm: cttls.SignatureAndHashAlgorithm{Hash: cttls.SHA256, Signature: cttls.ECDSA},
			Signature: []byte{0},
		},
	}
	copy(sct.LogID.KeyID[:], id)
	if tbs != nil {
		leaf := ct.MerkleTreeLeaf{
			Version:  ct.V1,
			LeafType: ct.TimestampedEntryLeafType,
			TimestampedEntry: &ct.TimestampedEntry{
				EntryType: ct.PrecertLogEntryType,
				Timestamp: sct.Timestamp,
				PrecertEntry: &ct.PreCert{
					IssuerKeyHash:  sha256.Sum256(a.inter.RawSubjectPublicKeyInfo),
					TBSCertificate: tbs,
				},
			},
		}
		input, err := ct.SerializeSCTSignatureInput(sct, ct.LogEntry{Leaf: leaf})
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(input)
		if sct.Signature.Signature, err = ecdsa.SignASN1(rand.Reader, a.ctKey, sum[:]); err != nil {
			return nil, err
		}
	}
	raw, err := cttls.Marshal(sct)
	if err != nil {
		return nil, err
	}
	return cttls.Marshal(ctx509.SignedCertificateTimestampList{SCTList: []ctx509.SerializedSCT{{Val: raw}}})
}

// Log records DSSE signatures, as Rekor's dsse entry type does.
func (a *Authority) Log() sign.Transparency { return transparency{a} }

type transparency struct{ a *Authority }

func (t transparency) GetTransparencyLogEntry(ctx context.Context, certPEM []byte, b *protobundle.Bundle) error {
	env := b.GetDsseEnvelope()
	if env == nil {
		return errors.New("the log records DSSE envelopes only")
	}
	// The envelope as the Rekor client sends it.
	artifact, err := json.Marshal(env)
	if err != nil {
		return err
	}
	proposed, err := dsse.New().CreateProposedEntry(ctx, "", types.ArtifactProperties{
		ArtifactBytes: artifact, PublicKeyBytes: [][]byte{certPEM},
	})
	if err != nil {
		return err
	}
	entry, err := types.CreateVersionedEntry(proposed)
	if err != nil {
		return err
	}
	body, err := types.CanonicalizeEntry(ctx, entry)
	if err != nil {
		return err
	}
	logged, err := t.a.record(ctx, body, time.Now())
	if err != nil {
		return err
	}
	b.VerificationMaterial.TlogEntries = append(b.VerificationMaterial.TlogEntries, logged)
	return nil
}

// record enters body in a one-entry log at the given time and returns the
// entry with its signed promise and its inclusion proof.
func (a *Authority) record(ctx context.Context, body []byte, at time.Time) (*protorekor.TransparencyLogEntry, error) {
	id, err := logID(&a.logKey.PublicKey)
	if err != nil {
		return nil, err
	}
	const logIndex = 1000
	integrated := at.Unix()
	idHex := hex.EncodeToString(id)
	b64 := base64.StdEncoding.EncodeToString(body)
	// The promise signs the canonical JSON of these four fields, keys sorted.
	promised := fmt.Sprintf(`{"body":%q,"integratedTime":%d,"logID":%q,"logIndex":%d}`, b64, integrated, idHex, logIndex)
	sum := sha256.Sum256([]byte(promised))
	set, err := ecdsa.SignASN1(rand.Reader, a.logKey, sum[:])
	if err != nil {
		return nil, err
	}
	// A tree of one leaf: its root is the leaf's hash.
	leaf := sha256.Sum256(append([]byte{0}, body...))
	signer, err := signature.LoadECDSASignerVerifier(a.logKey, crypto.SHA256)
	if err != nil {
		return nil, err
	}
	checkpoint, err := util.CreateAndSignCheckpoint(ctx, "rekor.localhost", 1, 1, leaf[:], signer)
	if err != nil {
		return nil, err
	}
	rootHash := hex.EncodeToString(leaf[:])
	return tle.GenerateTransparencyLogEntry(models.LogEntryAnon{
		Body:           b64,
		IntegratedTime: new(integrated),
		LogID:          new(idHex),
		LogIndex:       new(int64(logIndex)),
		Verification: &models.LogEntryAnonVerification{
			SignedEntryTimestamp: set,
			InclusionProof: &models.InclusionProof{
				Checkpoint: new(string(checkpoint)),
				Hashes:     []string{},
				LogIndex:   new(int64(0)),
				RootHash:   &rootHash,
				TreeSize:   new(int64(1)),
			},
		},
	})
}

// Sign returns a bundle line, as a keyless receipt file holds one: compact
// JSON and a line break.
func (a *Authority) Sign(statement []byte, o SignOptions) ([]byte, error) {
	keypair, err := sign.NewEphemeralKeypair(nil)
	if err != nil {
		return nil, err
	}
	b, err := sign.Bundle(&sign.DSSEData{Data: statement, PayloadType: payloadType}, keypair, sign.BundleOptions{
		CertificateProvider:        certProvider{a: a, o: o},
		CertificateProviderOptions: &sign.CertificateProviderOptions{IDToken: Token(o.Issuer, o.Subject)},
		TransparencyLogs:           []sign.Transparency{a.Log()},
	})
	if err != nil {
		return nil, err
	}
	return Line(b)
}

// Line encodes a bundle as one line of compact JSON with a line break.
func Line(b *protobundle.Bundle) ([]byte, error) {
	raw, err := protojson.Marshal(b)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, err
	}
	return append(buf.Bytes(), '\n'), nil
}

// saved is the file Save writes: PEM blocks and the creation time.
type saved struct {
	Created  time.Time `json:"created"`
	Root     string    `json:"root"`
	Inter    string    `json:"intermediate"`
	InterKey string    `json:"intermediateKey"`
	CTKey    string    `json:"ctKey"`
	LogKey   string    `json:"logKey"`
}

// Save writes the authority to path, so that Load can give another process
// the same one.
func (a *Authority) Save(path string) error {
	certPEM := func(c *x509.Certificate) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
	}
	keyPEM := func(k *ecdsa.PrivateKey) (string, error) {
		der, err := x509.MarshalECPrivateKey(k)
		return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})), err
	}
	s := saved{Created: a.created, Root: certPEM(a.root), Inter: certPEM(a.inter)}
	var err error
	if s.InterKey, err = keyPEM(a.interKey); err != nil {
		return err
	}
	if s.CTKey, err = keyPEM(a.ctKey); err != nil {
		return err
	}
	if s.LogKey, err = keyPEM(a.logKey); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// Load reads an authority Save wrote.
func Load(path string) (*Authority, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s saved
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	block := func(text string) ([]byte, error) {
		b, _ := pem.Decode([]byte(text))
		if b == nil {
			return nil, fmt.Errorf("%s: a PEM block is missing", path)
		}
		return b.Bytes, nil
	}
	cert := func(text string) (*x509.Certificate, error) {
		der, err := block(text)
		if err != nil {
			return nil, err
		}
		return x509.ParseCertificate(der)
	}
	key := func(text string) (*ecdsa.PrivateKey, error) {
		der, err := block(text)
		if err != nil {
			return nil, err
		}
		return x509.ParseECPrivateKey(der)
	}
	a := &Authority{created: s.Created}
	if a.root, err = cert(s.Root); err != nil {
		return nil, err
	}
	if a.inter, err = cert(s.Inter); err != nil {
		return nil, err
	}
	if a.interKey, err = key(s.InterKey); err != nil {
		return nil, err
	}
	if a.ctKey, err = key(s.CTKey); err != nil {
		return nil, err
	}
	if a.logKey, err = key(s.LogKey); err != nil {
		return nil, err
	}
	return a, nil
}
