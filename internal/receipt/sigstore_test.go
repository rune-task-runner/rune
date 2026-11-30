package receipt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

func TestTUFFetcher(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/1.root.json" {
			_, _ = w.Write([]byte("root metadata"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	f := &tufFetcher{ctx: context.Background(), client: srv.Client()}

	got, err := f.DownloadFile(srv.URL+"/1.root.json", 100, 0)
	if err != nil || string(got) != "root metadata" {
		t.Fatalf("DownloadFile = %q, %v", got, err)
	}
	// The TUF client walks N+1.root.json until it gets this exact error.
	_, err = f.DownloadFile(srv.URL+"/2.root.json", 100, 0)
	var httpErr *metadata.ErrDownloadHTTP
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("404: err = %#v", err)
	}
	if _, err := f.DownloadFile(srv.URL+"/1.root.json", 4, 0); err == nil {
		t.Fatal("a body longer than the maximum was returned")
	}
	if _, err := f.DownloadFile("://bad", 100, 0); err == nil {
		t.Fatal("a bad URL was fetched")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := &tufFetcher{ctx: ctx, client: srv.Client()}
	if _, err := cancelled.DownloadFile(srv.URL+"/1.root.json", 100, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: err = %v", err)
	}
}

func TestPublicSigstoreFailsClosed(t *testing.T) {
	// A host that is not a TUF repository yields an error, never a root.
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	for _, signing := range []bool{false, true} {
		if s, err := publicSigstore(context.Background(), srv.Client(), srv.URL, signing); err == nil {
			t.Fatalf("signing %v: %+v from a host with no metadata", signing, s)
		}
	}
}

// signingConfig reads the fixture anew: a SigningConfig's With methods change
// the configuration they are called on.
func signingConfig(t *testing.T) *root.SigningConfig {
	t.Helper()
	data, err := os.ReadFile("testdata/signing_config.json")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := root.NewSigningConfigFromJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func TestServicesOf(t *testing.T) {
	sc := signingConfig(t)
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	s, err := servicesOf(sc, now)
	if err != nil {
		t.Fatal(err)
	}
	if s.CA == nil || len(s.Logs) != 1 || len(s.Timestamps) != 1 {
		t.Fatalf("services %+v", s)
	}

	// Without a timestamp authority none is used.
	if s, err := servicesOf(signingConfig(t).WithTimestampAuthorityURLs(), now); err != nil || len(s.Timestamps) != 0 {
		t.Fatalf("no timestamp authority: %+v %v", s, err)
	}
	// Before every service is valid, nothing can be selected.
	if _, err := servicesOf(sc, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("services selected before any is valid")
	}
	if _, err := servicesOf(signingConfig(t).WithRekorLogURLs(), now); err == nil {
		t.Fatal("no transparency log selected without an error")
	}
	lateTSA := signingConfig(t).WithTimestampAuthorityURLs(root.Service{URL: "https://t.example", MajorAPIVersion: 1, ValidityPeriodStart: now.Add(time.Hour)})
	if _, err := servicesOf(lateTSA, now); err == nil {
		t.Fatal("a timestamp authority not yet valid was selected")
	}
}
