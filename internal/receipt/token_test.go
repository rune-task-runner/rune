package receipt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGitHubToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Get("api-version") != "2.0":
			http.Error(w, "the request URL's own query was lost", http.StatusBadRequest)
		case r.URL.Query().Get("audience") != "sigstore":
			http.Error(w, "wrong audience", http.StatusBadRequest)
		case r.Header.Get("Authorization") != "bearer request-token":
			http.Error(w, "wrong bearer", http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(`{"value":"id-token"}`))
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	got, err := GitHubToken(ctx, srv.Client(), srv.URL+"/token?api-version=2.0", "request-token")
	if err != nil || got != "id-token" {
		t.Fatalf("GitHubToken = %q, %v", got, err)
	}
	if _, err := GitHubToken(ctx, srv.Client(), srv.URL+"/token?api-version=2.0", "wrong"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("a refused request: err = %v, want the status", err)
	}
	if _, err := GitHubToken(ctx, srv.Client(), "://bad", "request-token"); err == nil {
		t.Fatal("a bad URL gave a token")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := GitHubToken(cancelled, srv.Client(), srv.URL+"/token?api-version=2.0", "request-token"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: err = %v", err)
	}
}

func TestGitHubTokenBadAnswers(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":    "nope",
		"no value":    `{"value":""}`,
		"too long":    `{"value":"` + strings.Repeat("a", maxTokenAnswer) + `"}`,
		"wrong shape": `{"value":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			if got, err := GitHubToken(context.Background(), srv.Client(), srv.URL, "t"); err == nil {
				t.Fatalf("got %q", got)
			}
		})
	}
}
