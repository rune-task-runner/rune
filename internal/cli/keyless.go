package cli

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/rune-task-runner/rune/internal/receipt"
)

// Keyless signing of receipts (spec 062): with RUNE_RECEIPT_SIGNER=sigstore
// a run signs its receipts with short-lived keys that Sigstore certifies for
// the identity token of its CI job, instead of a stored key.

// SignerSigstore is the value of RUNE_RECEIPT_SIGNER that signs keylessly.
const SignerSigstore = "sigstore"

// tokenRequestTimeout bounds a request to GitHub Actions' token service.
const tokenRequestTimeout = 30 * time.Second

// signerMode reports whether receipts are signed keylessly, and refuses an
// environment that names no single way to sign.
func signerMode(opts Options) (bool, error) {
	switch opts.ReceiptSigner {
	case "":
		return false, nil
	case SignerSigstore:
		if opts.ReceiptKey != "" {
			return false, errors.New("RUNE_RECEIPT_SIGNER=sigstore and RUNE_RECEIPT_KEY are both set; unset one")
		}
		return true, nil
	}
	return false, fmt.Errorf("RUNE_RECEIPT_SIGNER: unknown signer %q; the only signer is %s", opts.ReceiptSigner, SignerSigstore)
}

// tokenSource is where identity tokens come from: SIGSTORE_ID_TOKEN, used as
// given, or else a request to GitHub Actions' token service for each one.
func tokenSource(opts Options) (func(context.Context) (string, error), error) {
	switch {
	case opts.IDToken != "":
		token := opts.IDToken
		return func(context.Context) (string, error) { return token, nil }, nil
	case opts.GitHubTokenURL != "" && opts.GitHubTokenRequest != "":
		client := &http.Client{Timeout: tokenRequestTimeout}
		requestURL, bearer := opts.GitHubTokenURL, opts.GitHubTokenRequest
		return func(ctx context.Context) (string, error) {
			token, err := receipt.GitHubToken(ctx, client, requestURL, bearer)
			if err != nil {
				return "", fmt.Errorf("the GitHub Actions identity token could not be requested: %w", err)
			}
			return token, nil
		}, nil
	}
	return nil, errors.New(`keyless signing needs an identity token: in GitHub Actions give the job "permissions: id-token: write"; elsewhere set SIGSTORE_ID_TOKEN`)
}

// sigstoreOf is the Sigstore source of opts: the public instance unless a
// test build gave another.
func sigstoreOf(opts Options) func(context.Context, bool) (*receipt.Sigstore, error) {
	if opts.Sigstore != nil {
		return opts.Sigstore
	}
	return receipt.PublicSigstore
}

// newKeyless prepares keyless signing: the token source, the instance's
// services, and the first certificate. Any failure means no body may run.
func newKeyless(ctx context.Context, opts Options) (*receipt.Keyless, error) {
	token, err := tokenSource(opts)
	if err != nil {
		return nil, err
	}
	s, err := sigstoreOf(opts)(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("keyless signing: the Sigstore signing configuration could not be fetched: %w", err)
	}
	k, err := receipt.NewKeyless(ctx, s, token)
	if err != nil {
		return nil, fmt.Errorf("keyless signing: %w", err)
	}
	return k, nil
}

// identityTrust reads the trusted identities of one command's flags; prefix
// is "--" for verify and attach, "--reuse-" for reuse. A problem is a usage
// error.
func identityTrust(prefix string, exact, patterns []string, issuer string) ([]receipt.Identity, error) {
	if len(exact)+len(patterns) == 0 {
		if issuer != "" {
			return nil, usagef("%sissuer needs %sidentity or %sidentity-regexp", prefix, prefix, prefix)
		}
		return nil, nil
	}
	if issuer == "" {
		return nil, usagef("%sissuer is required with %sidentity and %sidentity-regexp", prefix, prefix, prefix)
	}
	ids := make([]receipt.Identity, 0, len(exact)+len(patterns))
	for _, s := range exact {
		ids = append(ids, receipt.ExactIdentity(s))
	}
	for _, p := range patterns {
		id, err := receipt.PatternIdentity(p)
		if err != nil {
			return nil, usagef("%sidentity-regexp %s: %v", prefix, p, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// trustOf is the trust of one command: keys, and identities from issuer
// checked against the Sigstore trust root, which is fetched only when an
// identity is trusted. what names the command or flag when the fetch fails.
func trustOf(ctx context.Context, opts Options, keys []ed25519.PublicKey, ids []receipt.Identity, issuer, what string) (receipt.Trust, error) {
	t := receipt.Trust{Keys: keys}
	if len(ids) == 0 {
		return t, nil
	}
	s, err := sigstoreOf(opts)(ctx, false)
	if err != nil {
		return receipt.Trust{}, &CommandFailure{Err: fmt.Errorf("%s: the Sigstore trust root could not be fetched: %w", what, err)}
	}
	t.Identities, t.Issuer, t.Root = ids, issuer, s.Trust
	return t, nil
}
