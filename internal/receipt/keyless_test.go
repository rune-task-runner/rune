package receipt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/sign"

	"github.com/rune-task-runner/rune/internal/receipt/sigstoretest"
)

// countingCA counts the certificates it issues.
type countingCA struct {
	sign.CertificateProvider
	n   *atomic.Int32
	err error
}

func (c countingCA) GetCertificate(ctx context.Context, kp sign.Keypair, o *sign.CertificateProviderOptions) ([]byte, error) {
	if c.err != nil {
		return nil, c.err
	}
	c.n.Add(1)
	return c.CertificateProvider.GetCertificate(ctx, kp, o)
}

// failingLog refuses every entry.
type failingLog struct{}

func (failingLog) GetTransparencyLogEntry(context.Context, []byte, *protobundle.Bundle) error {
	return errors.New("the log is down")
}

// wrongLog records the entry of another envelope.
type wrongLog struct{ a *sigstoretest.Authority }

func (l wrongLog) GetTransparencyLogEntry(_ context.Context, _ []byte, b *protobundle.Bundle) error {
	line, err := l.a.Sign([]byte(`{"_type":"https://in-toto.io/Statement/v1"}`), sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghMain})
	if err != nil {
		return err
	}
	var other bundle.Bundle
	if err := other.UnmarshalJSON(line); err != nil {
		return err
	}
	b.VerificationMaterial.TlogEntries = append(b.VerificationMaterial.TlogEntries, other.VerificationMaterial.TlogEntries...)
	return nil
}

func ghToken(context.Context) (string, error) { return sigstoretest.Token(ghIssuer, ghMain), nil }

func testSigstore(t *testing.T) (*Sigstore, *sigstoretest.Authority, *atomic.Int32) {
	t.Helper()
	a, tr := authority(t)
	n := &atomic.Int32{}
	return &Sigstore{Trust: tr, CA: countingCA{CertificateProvider: a.CA(), n: n}, Logs: []sign.Transparency{a.Log()}}, a, n
}

func TestKeylessSign(t *testing.T) {
	s, _, n := testSigstore(t)
	ctx := context.Background()
	k, err := NewKeyless(ctx, s, ghToken)
	if err != nil {
		t.Fatal(err)
	}
	if n.Load() != 1 {
		t.Fatalf("NewKeyless asked for %d certificates", n.Load())
	}
	statement := statementOf(t, "test")
	line, err := k.Sign(ctx, statement)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(line, []byte("}\n")) || bytes.Count(line, []byte("\n")) != 1 {
		t.Fatalf("not one line: %q", line)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, line[:len(line)-1]); err != nil || compact.String() != string(line[:len(line)-1]) {
		t.Fatalf("not compact JSON: %q", line)
	}
	var probe struct{ MediaType string }
	if err := json.Unmarshal(line, &probe); err != nil || probe.MediaType != "application/vnd.dev.sigstore.bundle.v0.3+json" {
		t.Fatalf("media type %q, %v", probe.MediaType, err)
	}
	payload, signer, err := Open(line, keylessTrust(s.Trust))
	if err != nil || !bytes.Equal(payload, statement) || signer != (Signer{ID: ghMain, Issuer: ghIssuer}) {
		t.Fatalf("Open: %q %+v %v", payload, signer, err)
	}
	if _, err := k.Sign(ctx, statement); err != nil || n.Load() != 1 {
		t.Fatalf("a second receipt within the certificate's life: %v, %d certificates", err, n.Load())
	}
}

func TestKeylessRenews(t *testing.T) {
	s, _, n := testSigstore(t)
	ctx := context.Background()
	k, err := NewKeyless(ctx, s, ghToken)
	if err != nil {
		t.Fatal(err)
	}
	first := k.key
	// Nine minutes into a ten minute certificate, until a new one is issued.
	k.now = func() time.Time {
		if n.Load() > 1 {
			return time.Now()
		}
		return time.Now().Add(9 * time.Minute)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			line, err := k.Sign(ctx, statementOf(t, "test"))
			if err == nil {
				_, _, err = Open(line, keylessTrust(s.Trust))
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n.Load() != 2 || k.key == first {
		t.Fatalf("%d certificates, key renewed: %v; want one renewal with a new key", n.Load(), k.key != first)
	}
}

func TestKeylessFailures(t *testing.T) {
	ctx := context.Background()
	s, a, _ := testSigstore(t)
	badToken := func(context.Context) (string, error) { return "", errors.New("no token") }
	if _, err := NewKeyless(ctx, s, badToken); err == nil || err.Error() != "no token" {
		t.Fatalf("token error: %v", err)
	}
	refusing := *s
	refusing.CA = countingCA{CertificateProvider: a.CA(), n: &atomic.Int32{}, err: errors.New("refused")}
	if _, err := NewKeyless(ctx, &refusing, ghToken); err == nil || err.Error() != "no certificate for the identity token: refused" {
		t.Fatalf("CA error: %v", err)
	}
	notJWT := func(context.Context) (string, error) { return "x", nil }
	if _, err := NewKeyless(ctx, s, notJWT); err == nil {
		t.Fatal("a token the CA refuses gave a signer")
	}

	for name, log := range map[string]sign.Transparency{
		"the log fails":                 failingLog{},
		"the log records other content": wrongLog{a},
	} {
		t.Run(name, func(t *testing.T) {
			broken := *s
			broken.Logs = []sign.Transparency{log}
			k, err := NewKeyless(ctx, &broken, ghToken)
			if err != nil {
				t.Fatal(err)
			}
			if line, err := k.Sign(ctx, statementOf(t, "test")); err == nil || line != nil {
				t.Fatalf("Sign = %q, %v", line, err)
			}
		})
	}

	// A renewal that fails leaves no line.
	k, err := NewKeyless(ctx, s, ghToken)
	if err != nil {
		t.Fatal(err)
	}
	k.now = func() time.Time { return time.Now().Add(time.Hour) }
	k.token = badToken
	if line, err := k.Sign(ctx, statementOf(t, "test")); err == nil || line != nil {
		t.Fatalf("failed renewal: %q, %v", line, err)
	}
}

// notACertCA answers with bytes that are not a certificate.
type notACertCA struct{}

func (notACertCA) GetCertificate(context.Context, sign.Keypair, *sign.CertificateProviderOptions) ([]byte, error) {
	return []byte("not a certificate"), nil
}

func TestKeylessCAAnswerNotACertificate(t *testing.T) {
	s, _, _ := testSigstore(t)
	s.CA = notACertCA{}
	if _, err := NewKeyless(context.Background(), s, ghToken); err == nil || !strings.HasPrefix(err.Error(), "no certificate for the identity token: ") {
		t.Fatalf("err = %v", err)
	}
}
