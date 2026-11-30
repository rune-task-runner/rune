package cli

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/sign"

	"github.com/rune-task-runner/rune/internal/receipt"
	"github.com/rune-task-runner/rune/internal/receipt/sigstoretest"
)

const (
	testIssuer   = "https://token.actions.githubusercontent.com"
	testIdentity = "https://github.com/acme/app/.github/workflows/ci.yml@refs/heads/main"
)

// testAuthority is a private Sigstore, and the options that sign keylessly
// with it.
func testAuthority(t *testing.T) (*sigstoretest.Authority, Options) {
	t.Helper()
	a, err := sigstoretest.New()
	if err != nil {
		t.Fatal(err)
	}
	return a, Options{
		ReceiptSigner: SignerSigstore,
		IDToken:       sigstoretest.Token(testIssuer, testIdentity),
		Sigstore:      sigstoreFrom(t, a, a.Log()),
	}
}

// sigstoreFrom gives the authority as a Sigstore source, with log as its
// transparency log.
func sigstoreFrom(t *testing.T, a *sigstoretest.Authority, log sign.Transparency) func(context.Context, bool) (*receipt.Sigstore, error) {
	t.Helper()
	trust, err := a.TrustedRoot()
	if err != nil {
		t.Fatal(err)
	}
	return func(_ context.Context, signing bool) (*receipt.Sigstore, error) {
		if !signing {
			return &receipt.Sigstore{Trust: trust}, nil
		}
		return &receipt.Sigstore{Trust: trust, CA: a.CA(), Logs: []sign.Transparency{log}}, nil
	}
}

// identityTrusted trusts the test identity, checked against a's root.
func identityTrusted(t *testing.T, a *sigstoretest.Authority) receipt.Trust {
	t.Helper()
	trust, err := a.TrustedRoot()
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Trust{Identities: []receipt.Identity{receipt.ExactIdentity(testIdentity)}, Issuer: testIssuer, Root: trust}
}

func TestSignerMode(t *testing.T) {
	for _, c := range []struct {
		opts    Options
		keyless bool
		err     string
	}{
		{Options{}, false, ""},
		{Options{ReceiptKey: "pem"}, false, ""},
		{Options{ReceiptSigner: "sigstore"}, true, ""},
		{Options{ReceiptSigner: "gpg"}, false, `RUNE_RECEIPT_SIGNER: unknown signer "gpg"; the only signer is sigstore`},
		{Options{ReceiptSigner: "sigstore", ReceiptKey: "pem"}, false, "RUNE_RECEIPT_SIGNER=sigstore and RUNE_RECEIPT_KEY are both set; unset one"},
	} {
		keyless, err := signerMode(c.opts)
		if keyless != c.keyless || (err == nil) != (c.err == "") || (err != nil && err.Error() != c.err) {
			t.Errorf("%+v: %v, %v", c.opts, keyless, err)
		}
	}
}

func TestTokenSource(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "bearer request" || r.URL.Query().Get("audience") != "sigstore" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"value":"from-github"}`))
	}))
	defer srv.Close()

	// The explicit token wins.
	token, err := tokenSource(Options{IDToken: "explicit", GitHubTokenURL: srv.URL, GitHubTokenRequest: "request"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := token(ctx); got != "explicit" || err != nil {
		t.Fatalf("explicit: %q %v", got, err)
	}
	token, err = tokenSource(Options{GitHubTokenURL: srv.URL + "/?api-version=2.0", GitHubTokenRequest: "request"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := token(ctx); got != "from-github" || err != nil {
		t.Fatalf("github: %q %v", got, err)
	}
	token, _ = tokenSource(Options{GitHubTokenURL: srv.URL, GitHubTokenRequest: "wrong"})
	if _, err := token(ctx); err == nil || !strings.HasPrefix(err.Error(), "the GitHub Actions identity token could not be requested: ") {
		t.Fatalf("refused: %v", err)
	}
	for _, opts := range []Options{{}, {GitHubTokenURL: srv.URL}, {GitHubTokenRequest: "request"}} {
		if _, err := tokenSource(opts); err == nil || err.Error() != `keyless signing needs an identity token: in GitHub Actions give the job "permissions: id-token: write"; elsewhere set SIGSTORE_ID_TOKEN` {
			t.Errorf("%+v: %v", opts, err)
		}
	}
}

func TestNewReceiptSignerKeyless(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	runefile := filepath.Join(dir, "Runefile")
	writeTestFile(t, runefile, "set receipts\n")
	ctx := context.Background()
	_, opts := testAuthority(t)
	opts.Stderr = &strings.Builder{}

	s, err := newReceiptSigner(ctx, opts, runefile, []string{runefile}, func(s string) string { return s })
	if err != nil {
		t.Fatal(err)
	}
	if s.keyless == nil || s.key != nil {
		t.Fatalf("signer: keyless %v, key %v", s.keyless != nil, s.key != nil)
	}
	keyDir, _ := receiptKeyDir(os.Getenv, runtime.GOOS, os.UserHomeDir)
	if _, err := os.Stat(filepath.Join(keyDir, receipt.KeyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a local key was made: %v", err)
	}

	broken := opts
	broken.Sigstore = func(context.Context, bool) (*receipt.Sigstore, error) { return nil, errors.New("offline") }
	if _, err := newReceiptSigner(ctx, broken, runefile, nil, func(s string) string { return s }); err == nil ||
		err.Error() != "keyless signing: the Sigstore signing configuration could not be fetched: offline" {
		t.Fatalf("services: %v", err)
	}
	refused := opts
	refused.IDToken = "not a token"
	if _, err := newReceiptSigner(ctx, refused, runefile, nil, func(s string) string { return s }); err == nil ||
		!strings.HasPrefix(err.Error(), "keyless signing: no certificate for the identity token: ") {
		t.Fatalf("certificate: %v", err)
	}
	noToken := opts
	noToken.IDToken = ""
	if _, err := newReceiptSigner(ctx, noToken, runefile, nil, func(s string) string { return s }); err == nil ||
		!strings.HasPrefix(err.Error(), "keyless signing needs an identity token") {
		t.Fatalf("no token: %v", err)
	}
	both := opts
	both.ReceiptKey = "pem"
	if _, err := newReceiptSigner(ctx, both, runefile, nil, func(s string) string { return s }); err == nil || !strings.Contains(err.Error(), "both set") {
		t.Fatalf("both: %v", err)
	}
}

func TestReceiptKeyRefusesKeyless(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "Runefile"), "build:\n    @echo hi\n")
	_, stderr, err := runReceiptKey(t, dir, Options{ReceiptSigner: SignerSigstore})
	if CodeFor(err) != ExitUsage || err.Error() != "RUNE_RECEIPT_SIGNER=sigstore signs without a key; trust the job's identity instead: rune verify --issuer URL --identity IDENTITY" {
		t.Fatalf("err = %v, stderr %q", err, stderr)
	}
	keyDir, _ := receiptKeyDir(os.Getenv, runtime.GOOS, os.UserHomeDir)
	if _, err := os.Stat(filepath.Join(keyDir, receipt.KeyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a local key was made: %v", err)
	}
	if _, _, err := runReceiptKey(t, dir, Options{ReceiptSigner: "gpg"}); CodeFor(err) != ExitUsage {
		t.Fatalf("unknown signer: %v", err)
	}
}

func TestIdentityTrust(t *testing.T) {
	ids, err := identityTrust("--", []string{"a"}, []string{`b.*`}, "i")
	if err != nil || len(ids) != 2 || !ids[0].Matches("a") || !ids[1].Matches("bcd") || ids[1].Matches("xb") {
		t.Fatalf("identities %+v, %v", ids, err)
	}
	if ids, err := identityTrust("--", nil, nil, ""); err != nil || ids != nil {
		t.Fatalf("none: %+v, %v", ids, err)
	}
	for _, prefix := range []string{"--", "--reuse-"} {
		for _, c := range []struct {
			exact, patterns []string
			issuer, want    string
		}{
			{[]string{"a"}, nil, "", prefix + "issuer is required with " + prefix + "identity and " + prefix + "identity-regexp"},
			{nil, []string{"a"}, "", prefix + "issuer is required with " + prefix + "identity and " + prefix + "identity-regexp"},
			{nil, nil, "i", prefix + "issuer needs " + prefix + "identity or " + prefix + "identity-regexp"},
			{nil, []string{"("}, "i", prefix + "identity-regexp (: error parsing regexp: missing closing ): `(`"},
		} {
			_, err := identityTrust(prefix, c.exact, c.patterns, c.issuer)
			if CodeFor(err) != ExitUsage || err.Error() != c.want {
				t.Errorf("%+v: %v, want %q", c, err, c.want)
			}
		}
	}
}

func TestTrustOf(t *testing.T) {
	ctx := context.Background()
	key := []ed25519.PublicKey{make(ed25519.PublicKey, ed25519.PublicKeySize)}
	never := Options{Sigstore: func(context.Context, bool) (*receipt.Sigstore, error) {
		t.Fatal("the trust root was fetched with no identity trusted")
		return nil, nil
	}}
	tr, err := trustOf(ctx, never, key, nil, "", "verify")
	if err != nil || len(tr.Keys) != 1 || tr.Root != nil || tr.Identities != nil {
		t.Fatalf("keys only: %+v, %v", tr, err)
	}

	_, opts := testAuthority(t)
	ids := []receipt.Identity{receipt.ExactIdentity(testIdentity)}
	tr, err = trustOf(ctx, opts, key, ids, testIssuer, "verify")
	if err != nil || tr.Root == nil || tr.Issuer != testIssuer || len(tr.Identities) != 1 || len(tr.Keys) != 1 {
		t.Fatalf("identities: %+v, %v", tr, err)
	}

	failing := Options{Sigstore: func(context.Context, bool) (*receipt.Sigstore, error) { return nil, errors.New("offline") }}
	_, err = trustOf(ctx, failing, key, ids, testIssuer, "verify")
	var cf *CommandFailure
	if !errors.As(err, &cf) || err.Error() != "verify: the Sigstore trust root could not be fetched: offline" {
		t.Fatalf("offline: %v", err)
	}
}

func TestSigstoreOf(t *testing.T) {
	if sigstoreOf(Options{}) == nil {
		t.Fatal("no Sigstore source without a test one")
	}
	called := false
	given := func(context.Context, bool) (*receipt.Sigstore, error) { called = true; return nil, nil }
	_, _ = sigstoreOf(Options{Sigstore: given})(context.Background(), false)
	if !called {
		t.Fatal("the given source was not used")
	}
}
