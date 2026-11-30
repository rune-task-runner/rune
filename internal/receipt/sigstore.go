package receipt

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/sign"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

// sigstoreTimeout bounds every request to the public Sigstore instance.
const sigstoreTimeout = 30 * time.Second

// Sigstore is what keyless signing uses and what a keyless receipt is
// checked against (spec 062). Checking needs only Trust.
type Sigstore struct {
	Trust      root.TrustedMaterial
	CA         sign.CertificateProvider
	Logs       []sign.Transparency
	Timestamps []*sign.TimestampAuthority
}

// PublicSigstore fetches the public Sigstore instance's trusted root through
// its TUF repository and, when signing, its signing configuration and the
// services that configuration selects. Nothing is written to disk.
func PublicSigstore(ctx context.Context, signing bool) (*Sigstore, error) {
	return publicSigstore(ctx, &http.Client{Timeout: sigstoreTimeout}, "", signing)
}

// publicSigstore is PublicSigstore from another TUF repository; an empty
// repoURL means the public one.
func publicSigstore(ctx context.Context, client *http.Client, repoURL string, signing bool) (*Sigstore, error) {
	opts := tuf.DefaultOptions()
	opts.DisableLocalCache = true
	opts.Fetcher = &tufFetcher{ctx: ctx, client: client}
	if repoURL != "" {
		opts.RepositoryBaseURL = repoURL
	}
	c, err := tuf.New(opts)
	if err != nil {
		return nil, err
	}
	trust, err := root.GetTrustedRoot(c)
	if err != nil {
		return nil, err
	}
	if !signing {
		return &Sigstore{Trust: trust}, nil
	}
	sc, err := root.GetSigningConfig(c)
	if err != nil {
		return nil, err
	}
	s, err := servicesOf(sc, time.Now())
	if err != nil {
		return nil, err
	}
	s.Trust = trust
	return s, nil
}

// servicesOf picks, from a signing configuration, the certificate authority,
// transparency logs and timestamp authorities this rune can use at now, as
// the configuration's selectors say.
func servicesOf(sc *root.SigningConfig, now time.Time) (*Sigstore, error) {
	ca, err := root.SelectService(sc.FulcioCertificateAuthorityURLs(), sign.FulcioAPIVersions, now)
	if err != nil {
		return nil, fmt.Errorf("certificate authority: %w", err)
	}
	s := &Sigstore{CA: sign.NewFulcio(&sign.FulcioOptions{BaseURL: ca.URL, Timeout: sigstoreTimeout})}
	logs, err := root.SelectServices(sc.RekorLogURLs(), sc.RekorLogURLsConfig(), sign.RekorAPIVersions, now)
	if err != nil {
		return nil, fmt.Errorf("transparency log: %w", err)
	}
	for _, l := range logs {
		s.Logs = append(s.Logs, sign.NewRekor(&sign.RekorOptions{BaseURL: l.URL, Timeout: sigstoreTimeout, Version: l.MajorAPIVersion}))
	}
	if len(sc.TimestampAuthorityURLs()) > 0 {
		tsas, err := root.SelectServices(sc.TimestampAuthorityURLs(), sc.TimestampAuthorityURLsConfig(), sign.TimestampAuthorityAPIVersions, now)
		if err != nil {
			return nil, fmt.Errorf("timestamp authority: %w", err)
		}
		for _, ts := range tsas {
			s.Timestamps = append(s.Timestamps, sign.NewTimestampAuthority(&sign.TimestampAuthorityOptions{URL: ts.URL, Timeout: sigstoreTimeout}))
		}
	}
	return s, nil
}

// tufFetcher downloads TUF metadata with a context and a bounded client. The
// library's default fetcher retries without a context, and the fetcher
// interface carries none, so the context is held here.
type tufFetcher struct {
	ctx    context.Context //nolint:containedctx // the fetcher interface has no context parameter
	client *http.Client
}

func (f *tufFetcher) DownloadFile(urlPath string, maxLength int64, _ time.Duration) ([]byte, error) {
	req, err := http.NewRequestWithContext(f.ctx, http.MethodGet, urlPath, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// The TUF client relies on this exact error, for a 404, to learn that
		// no newer root metadata exists.
		return nil, &metadata.ErrDownloadHTTP{StatusCode: resp.StatusCode, URL: urlPath}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLength+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxLength {
		return nil, &metadata.ErrDownloadLengthMismatch{Msg: fmt.Sprintf("%s is longer than %d bytes", urlPath, maxLength)}
	}
	return body, nil
}
