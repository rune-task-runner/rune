package receipt

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/sigstore/sigstore-go/pkg/sign"
	"google.golang.org/protobuf/encoding/protojson"
)

// renewBefore is how long before its end a certificate is replaced: room
// for the log to answer while the certificate is still valid.
const renewBefore = 2 * time.Minute

// Keyless signs receipts without a stored key (spec 062): each signature is
// made with a short-lived key, held only in memory, that the certificate
// authority certified for the identity in an identity token, and is recorded
// in the transparency logs.
type Keyless struct {
	sigstore *Sigstore
	token    func(context.Context) (string, error)
	now      func() time.Time

	// mu makes receipts that finish together share one renewal.
	mu       sync.Mutex
	key      sign.Keypair
	cert     []byte // DER
	notAfter time.Time
}

// NewKeyless gets the first certificate, so that a signer that cannot work
// fails before anything runs.
func NewKeyless(ctx context.Context, s *Sigstore, token func(context.Context) (string, error)) (*Keyless, error) {
	k := &Keyless{sigstore: s, token: token, now: time.Now}
	if err := k.renew(ctx); err != nil {
		return nil, err
	}
	return k, nil
}

// renew replaces the key and its certificate. The caller holds mu, or is
// NewKeyless.
func (k *Keyless) renew(ctx context.Context) error {
	key, err := sign.NewEphemeralKeypair(nil)
	if err != nil {
		return err
	}
	token, err := k.token(ctx)
	if err != nil {
		return err
	}
	der, err := k.sigstore.CA.GetCertificate(ctx, key, &sign.CertificateProviderOptions{IDToken: token})
	if err != nil {
		return fmt.Errorf("no certificate for the identity token: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return fmt.Errorf("no certificate for the identity token: %w", err)
	}
	k.key, k.cert, k.notAfter = key, der, cert.NotAfter
	return nil
}

// heldCert gives sign.Bundle the certificate already held, so that it does
// not ask the authority again for every receipt.
type heldCert []byte

func (c heldCert) GetCertificate(context.Context, sign.Keypair, *sign.CertificateProviderOptions) ([]byte, error) {
	return c, nil
}

// Sign wraps statement in a DSSE envelope, signs it, records the signature in
// the logs, and returns the Sigstore bundle as one line of compact JSON with
// its line break. The bundle is verified against the trusted root before it
// is returned, so a line that would not verify is never written.
func (k *Keyless) Sign(ctx context.Context, statement []byte) ([]byte, error) {
	k.mu.Lock()
	if k.now().Add(renewBefore).After(k.notAfter) {
		if err := k.renew(ctx); err != nil {
			k.mu.Unlock()
			return nil, err
		}
	}
	key, cert := k.key, k.cert
	k.mu.Unlock()

	b, err := sign.Bundle(&sign.DSSEData{Data: statement, PayloadType: PayloadType}, key, sign.BundleOptions{
		CertificateProvider:  heldCert(cert),
		TransparencyLogs:     k.sigstore.Logs,
		TimestampAuthorities: k.sigstore.Timestamps,
		Context:              ctx,
		TrustedRoot:          k.sigstore.Trust,
	})
	if err != nil {
		return nil, err
	}
	raw, err := protojson.Marshal(b)
	if err != nil {
		return nil, err
	}
	// The protobuf encoder may add spaces; compact JSON keeps the bytes of a
	// receipt stable wherever it is copied.
	var line bytes.Buffer
	if err := json.Compact(&line, raw); err != nil {
		return nil, err
	}
	line.WriteByte('\n')
	return line.Bytes(), nil
}
