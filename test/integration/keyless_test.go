package integration

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rune-task-runner/rune/internal/receipt"
	"github.com/rune-task-runner/rune/internal/receipt/sigstoretest"
)

// Spec 062: keyless signing through the real binary. A private Sigstore
// stands in for the public one through RUNE_TEST_SIGSTORE, which only
// -tags runetest binaries read; the identity token comes from
// SIGSTORE_ID_TOKEN or from a GitHub Actions token service the test serves.

const (
	ghIssuer   = "https://token.actions.githubusercontent.com"
	ghIdentity = "https://github.com/acme/app/.github/workflows/ci.yml@refs/heads/main"
)

// keylessAuthority saves a private Sigstore where the binary can load it.
func keylessAuthority(t *testing.T) (a *sigstoretest.Authority, path string) {
	t.Helper()
	a, err := sigstoretest.New()
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "sigstore.json")
	if err := a.Save(path); err != nil {
		t.Fatal(err)
	}
	return a, path
}

// keylessEnv is the environment of a keyless run with a, signing for the
// GitHub identity of main through SIGSTORE_ID_TOKEN. The GitHub token
// variables are cleared, so a CI that runs these tests with them set does
// not change what is tested.
func keylessEnv(env []string, path string) []string {
	return append(env,
		"RUNE_TEST_SIGSTORE="+path,
		"RUNE_RECEIPT_SIGNER=sigstore",
		"SIGSTORE_ID_TOKEN="+sigstoretest.Token(ghIssuer, ghIdentity),
		"ACTIONS_ID_TOKEN_REQUEST_URL=",
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN=",
	)
}

// identityTrust trusts the GitHub identity of main, checked against a.
func identityTrust(t *testing.T, a *sigstoretest.Authority) receipt.Trust {
	t.Helper()
	trust, err := a.TrustedRoot()
	if err != nil {
		t.Fatal(err)
	}
	return receipt.Trust{Identities: []receipt.Identity{receipt.ExactIdentity(ghIdentity)}, Issuer: ghIssuer, Root: trust}
}

// keylessRead opens every receipt of the project as a keyless receipt of the
// GitHub identity of main.
func keylessRead(t *testing.T, dir string, a *sigstoretest.Authority) []receipt.Receipt {
	t.Helper()
	stored, err := receipt.List(receipt.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	var out []receipt.Receipt
	for _, s := range stored {
		if !bytes.HasPrefix(s.Data, []byte(`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"`)) {
			t.Fatalf("%s is not a bundle line: %.80s", s.Name, s.Data)
		}
		payload, signer, err := receipt.Open(s.Data, identityTrust(t, a))
		if err != nil || signer.ID != ghIdentity || signer.Issuer != ghIssuer {
			t.Fatalf("%s: %+v %v", s.Name, signer, err)
		}
		rc, err := receipt.ParseStatement(payload)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rc)
	}
	return out
}

// keylessRunefile's check prints what a body can see of the signing
// environment; nested runs the binary under test from a body.
const keylessRunefile = "set receipts\n\n" +
	"check:\n    @echo \"[$SIGSTORE_ID_TOKEN][$ACTIONS_ID_TOKEN_REQUEST_URL][$ACTIONS_ID_TOKEN_REQUEST_TOKEN][$RUNE_RECEIPT_SIGNER]\"\n\n" +
	"mark:\n    @echo ran > marker.txt\n\n" +
	"nested:\n    @\"$RUNE_BIN\" receipt key\n"

func keylessProject(t *testing.T) (dir string, env []string) {
	t.Helper()
	return rcptProject(t, keylessRunefile, map[string]string{".gitignore": "marker.txt\n"})
}

// US1, SC-001, SC-003: every receipt is keyless, no key is made, and no
// body sees the token or the means to request one.
func TestKeylessSigning(t *testing.T) {
	a, path := keylessAuthority(t)

	t.Run("SIGSTORE_ID_TOKEN", func(t *testing.T) {
		dir, env := keylessProject(t)
		env = keylessEnv(env, path)
		// Set, so that the test sees them removed.
		env = append(env, "ACTIONS_ID_TOKEN_REQUEST_URL=http://token.invalid/", "ACTIONS_ID_TOKEN_REQUEST_TOKEN=request")
		r := run(t, dir, env, "check")
		if r.code != 0 || r.stdout != "[][][][]\n" {
			t.Fatalf("run: %+v", r)
		}
		if list := keylessRead(t, dir, a); len(list) != 1 || list[0].Task != "check" || list[0].Status != receipt.StatusPassed {
			t.Fatalf("receipts %+v", list)
		}
		state := strings.TrimPrefix(env[0], "XDG_STATE_HOME=")
		if _, err := os.Stat(filepath.Join(state, "rune", "receipts", receipt.KeyFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a key was made: %v", err)
		}
	})

	t.Run("GitHub Actions token service", func(t *testing.T) {
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.URL.Query().Get("audience") != "sigstore" || r.URL.Query().Get("api-version") != "2.0" ||
				r.Header.Get("Authorization") != "bearer request" {
				http.Error(w, "refused", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"value":"` + sigstoretest.Token(ghIssuer, ghIdentity) + `"}`))
		}))
		defer srv.Close()
		dir, env := keylessProject(t)
		env = append(keylessEnv(env, path), "SIGSTORE_ID_TOKEN=",
			"ACTIONS_ID_TOKEN_REQUEST_URL="+srv.URL+"/token?api-version=2.0", "ACTIONS_ID_TOKEN_REQUEST_TOKEN=request")
		r := run(t, dir, env, "check")
		if r.code != 0 || r.stdout != "[][][][]\n" || requests.Load() != 1 {
			t.Fatalf("run: %+v, %d token requests", r, requests.Load())
		}
		if list := keylessRead(t, dir, a); len(list) != 1 {
			t.Fatalf("receipts %+v", list)
		}
	})

	t.Run("a nested rune signs with the machine key", func(t *testing.T) {
		dir, env := keylessProject(t)
		r := run(t, dir, append(keylessEnv(env, path), "RUNE_BIN="+runeBin), "nested")
		if r.code != 0 || !strings.Contains(r.stdout, "BEGIN PUBLIC KEY") {
			t.Fatalf("nested: %+v", r)
		}
	})

	t.Run("no token", func(t *testing.T) {
		dir, env := keylessProject(t)
		r := run(t, dir, append(keylessEnv(env, path), "SIGSTORE_ID_TOKEN="), "mark")
		if r.code != 2 || !strings.Contains(r.stderr, `keyless signing needs an identity token: in GitHub Actions give the job "permissions: id-token: write"; elsewhere set SIGSTORE_ID_TOKEN`) {
			t.Fatalf("no token: %+v", r)
		}
		if _, err := os.Stat(filepath.Join(dir, "marker.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a body ran without a token")
		}
	})

	t.Run("usage errors", func(t *testing.T) {
		dir, env := keylessProject(t)
		for _, c := range []struct {
			env  []string
			args []string
			want string
		}{
			{[]string{"RUNE_RECEIPT_SIGNER=gpg"}, []string{"mark"}, `RUNE_RECEIPT_SIGNER: unknown signer "gpg"; the only signer is sigstore`},
			{[]string{"RUNE_RECEIPT_KEY=pem"}, []string{"mark"}, "RUNE_RECEIPT_SIGNER=sigstore and RUNE_RECEIPT_KEY are both set; unset one"},
			{nil, []string{"receipt", "key"}, "RUNE_RECEIPT_SIGNER=sigstore signs without a key; trust the job's identity instead: rune verify --issuer URL --identity IDENTITY"},
		} {
			r := run(t, dir, append(keylessEnv(env, path), c.env...), c.args...)
			if r.code != 2 || !strings.Contains(r.stderr, c.want) {
				t.Errorf("%v %v: %+v", c.env, c.args, r)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "marker.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a body ran")
		}
	})
}

// keylessVerifyArgs trusts the GitHub identity of main.
var keylessVerifyArgs = []string{"verify", "--issuer", ghIssuer, "--identity", ghIdentity}

// editLine changes the JSON of a bundle line.
func editLine(t *testing.T, line []byte, change func(m map[string]any)) []byte {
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

func flipBase64(t *testing.T, s string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 1
	return base64.StdEncoding.EncodeToString(raw)
}

// US2, SC-002, SC-006: verify by identity, the ten refusals, no fetch
// without identity flags, and the trust root failure.
func TestKeylessVerify(t *testing.T) {
	a, path := keylessAuthority(t)
	dir, env := keylessProject(t)
	env = keylessEnv(env, path)
	if r := run(t, dir, env, "check"); r.code != 0 {
		t.Fatalf("run: %+v", r)
	}
	head := rcptGit(t, dir, "rev-parse", "--short=7", "HEAD")

	r := run(t, dir, env, append(keylessVerifyArgs, "HEAD", "check")...)
	if r.code != 0 || !strings.Contains(r.stdout, "check: passed at "+head+" (") || !strings.Contains(r.stdout, "signed by "+ghIdentity+")") {
		t.Fatalf("verify: %+v", r)
	}
	r = run(t, dir, env, "verify", "--json", "--issuer", ghIssuer, "--identity-regexp", `https://github\.com/acme/.*`, "HEAD", "check")
	if r.code != 0 || !strings.Contains(r.stdout, `"signer": "`+ghIdentity+`"`) || !strings.Contains(r.stdout, `"issuer": "`+ghIssuer+`"`) {
		t.Fatalf("pattern, JSON: %+v", r)
	}

	// No identity trusted: decided without the Sigstore source.
	missing := append(slices.Clone(env), "RUNE_TEST_SIGSTORE="+filepath.Join(t.TempDir(), "missing.json"))
	r = run(t, dir, missing, "verify", "HEAD", "check")
	if r.code != 1 || !strings.Contains(r.stdout, "check: not verified: signed by an untrusted identity "+ghIdentity+" (issuer "+ghIssuer+")") {
		t.Fatalf("nothing trusted: %+v", r)
	}
	r = run(t, dir, missing, append(keylessVerifyArgs, "HEAD", "check")...)
	if r.code != 1 || !strings.Contains(r.stderr, "verify: the Sigstore trust root could not be fetched: ") || strings.Contains(r.stdout, "check:") {
		t.Fatalf("trust root failure: %+v", r)
	}
	for _, args := range [][]string{
		{"verify", "--identity", ghIdentity, "HEAD", "check"},
		{"verify", "--issuer", ghIssuer, "HEAD", "check"},
		{"verify", "--issuer", ghIssuer, "--identity-regexp", "(", "HEAD", "check"},
	} {
		if r := run(t, dir, env, args...); r.code != 2 {
			t.Errorf("%v: %+v", args, r)
		}
	}

	// The receipt's statement, signed again as each fixture.
	stored, err := receipt.List(receipt.Dir(dir))
	if err != nil || len(stored) != 1 {
		t.Fatalf("receipts: %v %d", err, len(stored))
	}
	good := stored[0].Data
	statement, _, err := receipt.Open(good, identityTrust(t, a))
	if err != nil {
		t.Fatal(err)
	}
	other, _ := keylessAuthority(t)
	sign := func(by *sigstoretest.Authority, o sigstoretest.SignOptions) []byte {
		o.Issuer, o.Subject = cmp.Or(o.Issuer, ghIssuer), cmp.Or(o.Subject, ghIdentity)
		line, err := by.Sign(statement, o)
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	otherContent, err := a.Sign([]byte(`{"_type":"https://in-toto.io/Statement/v1"}`), sigstoretest.SignOptions{Issuer: ghIssuer, Subject: ghIdentity})
	if err != nil {
		t.Fatal(err)
	}
	const untrusted, bad = "signed by an untrusted identity", "the signature, certificate or transparency log entry does not verify"
	for name, c := range map[string]struct {
		line []byte
		args []string
		want string
	}{
		"untrusted identity": {good, []string{"verify", "--issuer", ghIssuer, "--identity", ghIdentity + "x"}, untrusted},
		"other issuer":       {good, []string{"verify", "--issuer", "https://other.example", "--identity", ghIdentity}, untrusted},
		"partial pattern":    {good, []string{"verify", "--issuer", ghIssuer, "--identity-regexp", `https://github\.com/acme`}, untrusted},
		"changed statement": {editLine(t, good, func(m map[string]any) {
			env := m["dsseEnvelope"].(map[string]any)
			payload, _ := base64.StdEncoding.DecodeString(env["payload"].(string))
			env["payload"] = base64.StdEncoding.EncodeToString(bytes.Replace(payload, []byte(`"durationMs":`), []byte(`"durationMs":1`), 1))
		}), keylessVerifyArgs, bad},
		"changed signature": {editLine(t, good, func(m map[string]any) {
			sig := m["dsseEnvelope"].(map[string]any)["signatures"].([]any)[0].(map[string]any)
			sig["sig"] = flipBase64(t, sig["sig"].(string))
		}), keylessVerifyArgs, bad},
		"another authority": {sign(other, sigstoretest.SignOptions{}), keylessVerifyArgs, bad},
		"no log entry": {editLine(t, good, func(m map[string]any) {
			delete(m["verificationMaterial"].(map[string]any), "tlogEntries")
		}), keylessVerifyArgs, bad},
		"log entry for other content": {editLine(t, good, func(m map[string]any) {
			var o map[string]any
			_ = json.Unmarshal(otherContent, &o)
			m["verificationMaterial"].(map[string]any)["tlogEntries"] = o["verificationMaterial"].(map[string]any)["tlogEntries"]
		}), keylessVerifyArgs, bad},
		"no certificate transparency timestamp": {sign(a, sigstoretest.SignOptions{NoSCT: true}), keylessVerifyArgs, bad},
		"signed after the certificate expired":  {sign(a, sigstoretest.SignOptions{Expired: true}), keylessVerifyArgs, bad},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.RemoveAll(receipt.Dir(dir)); err != nil {
				t.Fatal(err)
			}
			if err := receipt.Write(receipt.Dir(dir), "fixture", c.line); err != nil {
				t.Fatal(err)
			}
			r := run(t, dir, env, append(slices.Clone(c.args), "HEAD", "check")...)
			if r.code != 1 || !strings.Contains(r.stdout, "check: not verified: "+c.want) {
				t.Fatalf("%+v", r)
			}
		})
	}
}

// US3: a [reuse] task is skipped on a keyless receipt of a trusted
// identity, on the command line and in ci run, and the trust root is
// fetched before any body.
func TestKeylessReuse(t *testing.T) {
	_, path := keylessAuthority(t)
	dir, env := rcptProject(t, "set receipts\n\n[reuse]\ncheck:\n    @echo x >> ran.log\n", map[string]string{".gitignore": "*.log\n"})
	if r := run(t, dir, keylessEnv(slices.Clone(env), path), "check"); r.code != 0 {
		t.Fatalf("record: %+v", r)
	}
	plain := append(slices.Clone(env), "RUNE_TEST_SIGSTORE="+path)
	trust := []string{"--reuse-issuer", ghIssuer, "--reuse-identity", ghIdentity}

	r := run(t, dir, plain, append(slices.Clone(trust), "check")...)
	if r.code != 0 || ranLines(t, dir) != 1 || !strings.Contains(r.stderr, "signed by "+ghIdentity+")") || !strings.Contains(r.stderr, "reused: check (receipt ") {
		t.Fatalf("reuse: %+v, %d runs", r, ranLines(t, dir))
	}
	r = run(t, dir, plain, "--reuse-issuer", ghIssuer, "--reuse-identity-regexp", `https://github\.com/acme/.*`, "check")
	if r.code != 0 || ranLines(t, dir) != 1 || !strings.Contains(r.stderr, "reused: check (") {
		t.Fatalf("reuse by pattern: %+v", r)
	}
	r = run(t, dir, plain, append([]string{"ci", "run"}, append(slices.Clone(trust), "check")...)...)
	if r.code != 0 || ranLines(t, dir) != 1 || !strings.Contains(r.stderr, "reused: check (") {
		t.Fatalf("ci run: %+v", r)
	}
	r = run(t, dir, plain, "--reuse-issuer", ghIssuer, "--reuse-identity", ghIdentity+"x", "check")
	if r.code != 0 || ranLines(t, dir) != 2 || !strings.Contains(r.stderr, "not reused: check (") {
		t.Fatalf("another identity: %+v", r)
	}

	missing := append(slices.Clone(env), "RUNE_TEST_SIGSTORE="+filepath.Join(t.TempDir(), "missing.json"))
	r = run(t, dir, missing, append(slices.Clone(trust), "check")...)
	if r.code != 1 || ranLines(t, dir) != 2 || !strings.Contains(r.stderr, "--reuse-identity: the Sigstore trust root could not be fetched: ") {
		t.Fatalf("trust root failure: %+v", r)
	}
	if r := run(t, dir, plain, "--reuse-identity", ghIdentity, "check"); r.code != 2 || ranLines(t, dir) != 2 ||
		!strings.Contains(r.stderr, "--reuse-issuer is required with --reuse-identity and --reuse-identity-regexp") {
		t.Fatalf("no issuer: %+v", r)
	}
}

// US4, SC-007: keyless receipts are attached for a trusted identity and
// verify from the notes in a clone.
func TestKeylessNotes(t *testing.T) {
	_, path := keylessAuthority(t)
	dir, env := rcptProject(t, "set receipts\n\ntest:\n    @echo ok\n", map[string]string{})
	env = append(env, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	if r := run(t, dir, keylessEnv(slices.Clone(env), path), "test"); r.code != 0 {
		t.Fatalf("run: %+v", r)
	}
	plain := append(slices.Clone(env), "RUNE_TEST_SIGSTORE="+path)
	if r := run(t, dir, plain, "receipt", "attach"); r.code != 1 {
		t.Fatalf("attach without trust: %+v", r)
	}
	r := run(t, dir, plain, "receipt", "attach", "--issuer", ghIssuer, "--identity", ghIdentity)
	if r.code != 0 || !strings.Contains(r.stderr, "attached 1 receipts to ") {
		t.Fatalf("attach: %+v", r)
	}

	remote := filepath.Join(t.TempDir(), "remote.git")
	rcptGit(t, dir, "init", "-q", "--bare", remote)
	rcptGit(t, dir, "push", "-q", remote, "HEAD:refs/heads/main", "refs/notes/rune-receipts")
	clone := filepath.Join(t.TempDir(), "clone")
	rcptGit(t, dir, "clone", "-q", "-b", "main", remote, clone)
	rcptGit(t, clone, "fetch", "-q", "origin", "refs/notes/rune-receipts:refs/notes/rune-receipts")
	elsewhere := []string{"XDG_STATE_HOME=" + t.TempDir(), "RUNE_RECEIPT_KEY=", "RUNE_TEST_SIGSTORE=" + path}
	wantVerified(t, run(t, clone, elsewhere, append(slices.Clone(keylessVerifyArgs), "HEAD", "test")...), "test: passed at ")
	if _, err := os.Stat(receipt.Dir(clone)); !os.IsNotExist(err) {
		t.Fatal("the clone has local receipts: the note was not what verified")
	}
}
