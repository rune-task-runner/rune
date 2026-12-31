package secrets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// reply is what a stand-in program answers.
type reply struct {
	out, err string
	fail     bool
	hang     bool
}

// fake is a Fetcher whose programs are the function reply. It records what
// each was started with.
type fake struct {
	*Fetcher
	calls    []string
	envs     [][]string
	dirs     []string
	warnings []string
}

// installPrograms puts an empty file of each program on the PATH, so that it
// is found. Nothing runs it.
func installPrograms(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

func newFake(t *testing.T, answer func(call string) reply) *fake {
	t.Helper()
	installPrograms(t, "aws", "vault", "op", "gcloud")
	f := &fake{}
	f.Fetcher = &Fetcher{
		Env:  []string{"HOME=/home/op", "AWS_ACCESS_KEY_ID=AMBIENT", "AWS_PROFILE=ambient", "AWS_BEARER_TOKEN_BEDROCK=ambient", "AWS_CONTAINER_CREDENTIALS_FULL_URI=http://role", "AWS_EC2_METADATA_DISABLED=false", "VAULT_ADDR=https://vault"},
		Warn: func(format string, args ...any) { f.warnings = append(f.warnings, fmt.Sprintf(format, args...)) },
		Run: func(ctx context.Context, cmd *exec.Cmd) error {
			name := strings.TrimSuffix(filepath.Base(cmd.Path), ".exe")
			call := strings.Join(append([]string{name}, cmd.Args[1:]...), " ")
			f.calls = append(f.calls, call)
			f.envs = append(f.envs, cmd.Env)
			f.dirs = append(f.dirs, cmd.Dir)
			if cmd.Stdin != nil {
				t.Errorf("%s has a standard input", call)
			}
			r := answer(call)
			_, _ = io.WriteString(cmd.Stdout, r.out)
			_, _ = io.WriteString(cmd.Stderr, r.err)
			if r.hang {
				<-ctx.Done()
				return ctx.Err()
			}
			if r.fail {
				return &exec.ExitError{}
			}
			return nil
		},
	}
	return f
}

func bind(t *testing.T, name, from string) Binding {
	t.Helper()
	ref, err := Parse(from)
	if err != nil {
		t.Fatal(err)
	}
	return Binding{Name: name, Ref: ref}
}

const (
	awsRef = "aws-sso:prod"
	vRef   = "vault:kv/app#password"
	opRef  = "op://Prod/db/password"
	gcpRef = "gcp-sm:projects/p/secrets/db/versions/3"
)

func awsJSON(end string) string {
	return `{"Version":1,"AccessKeyId":"AKIAEXAMPLE","SecretAccessKey":"aws-secret-key","SessionToken":"aws-session-token","Expiration":"` + end + `"}`
}

// FR-002: each provider's command, and the exact value of its answer.
func TestFetchSingleValues(t *testing.T) {
	cases := []struct{ name, from, out, call, want string }{
		{"kv v1", vRef, `{"lease_id":"","lease_duration":10,"data":{"password":"s3cret"}}`, "vault read -format=json kv/app", "s3cret"},
		{"kv v2", "vault:secret/data/app#password", `{"data":{"data":{"password":"s3cret"},"metadata":{"version":2}}}`, "vault read -format=json secret/data/app", "s3cret"},
		{"kv v1 field called data", "vault:kv/app#data", `{"data":{"data":"s3cret"}}`, "vault read -format=json kv/app", "s3cret"},
		{"number", vRef, `{"data":{"password":12345678901234567890}}`, "vault read -format=json kv/app", "12345678901234567890"},
		{"boolean", vRef, `{"data":{"password":false}}`, "vault read -format=json kv/app", "false"},
		{"op", opRef, "s3cret\n", "op read --no-newline op://Prod/db/password", "s3cret\n"},
		{"gcp", gcpRef, `{"name":"n","payload":{"data":"czNjcmV0"}}`, "gcloud secrets versions access 3 --secret=db --project=p --format=json --quiet", "s3cret"},
		{"gcp url alphabet", gcpRef, `{"payload":{"data":"Pz8_Pj4-"}}`, "gcloud secrets versions access 3 --secret=db --project=p --format=json --quiet", "???>>>"},
		{"gcp padding", gcpRef, `{"payload":{"data":"czNjcmV0cw=="}}`, "gcloud secrets versions access 3 --secret=db --project=p --format=json --quiet", "s3crets"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, func(string) reply { return reply{out: c.out} })
			creds, err := f.Fetch(t.Context(), []Binding{bind(t, "X", c.from)})
			if err != nil {
				t.Fatal(err)
			}
			defer creds.Release(t.Context())
			if !slices.Equal(creds.Env, []string{"X=" + c.want}) || !slices.Equal(creds.Values, []string{c.want}) {
				t.Errorf("env %q, values %q, want %q", creds.Env, creds.Values, c.want)
			}
			if !slices.Equal(f.calls, []string{c.call}) {
				t.Errorf("calls %q, want %q", f.calls, c.call)
			}
			if got := creds.Environ([]string{"A=1", "X=old"}); !slices.Equal(got, []string{"A=1", "X=" + c.want}) {
				t.Errorf("Environ = %q", got)
			}
		})
	}
}

// FR-003, FR-015: the body gets the profile's keys and no other identity,
// and so does the aws program.
func TestFetchAWS(t *testing.T) {
	end := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	f := newFake(t, func(string) reply { return reply{out: awsJSON(end)} })
	creds, err := f.Fetch(t.Context(), []Binding{bind(t, AWSProfile, awsRef)})
	if err != nil {
		t.Fatal(err)
	}
	defer creds.Release(t.Context())
	if want := []string{"aws configure export-credentials --profile prod --format process"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls %q", f.calls)
	}
	if want := []string{"HOME=/home/op", "VAULT_ADDR=https://vault", "AWS_EC2_METADATA_DISABLED=true"}; !slices.Equal(f.envs[0], want) {
		t.Errorf("the program's environment is %q, want %q", f.envs[0], want)
	}
	if home, err := os.UserHomeDir(); err == nil && f.dirs[0] != home {
		t.Errorf("the program runs in %q, want %q", f.dirs[0], home)
	}
	base := []string{"A=1"}
	for _, name := range append(slices.Clone(awsVariables), "AWS_BEARER_TOKEN_BEDROCK", "AWS_BEARER_TOKEN_OTHER") {
		base = append(base, name+"=ambient")
	}
	want := []string{"A=1", "AWS_ACCESS_KEY_ID=AKIAEXAMPLE", "AWS_SECRET_ACCESS_KEY=aws-secret-key", "AWS_SESSION_TOKEN=aws-session-token", "AWS_CREDENTIAL_EXPIRATION=" + end}
	if got := creds.Environ(base); !slices.Equal(got, want) {
		t.Errorf("Environ = %q, want %q", got, want)
	}
	if want := []string{"AKIAEXAMPLE", "aws-secret-key", "aws-session-token"}; !slices.Equal(creds.Values, want) {
		t.Errorf("values %q", creds.Values)
	}
}

// Long-term keys have no session token and no end.
func TestFetchAWSLongTerm(t *testing.T) {
	f := newFake(t, func(string) reply {
		return reply{out: `{"Version":1,"AccessKeyId":"AKIAEXAMPLE","SecretAccessKey":"aws-secret-key"}`}
	})
	creds, err := f.Fetch(t.Context(), []Binding{bind(t, AWSProfile, awsRef)})
	if err != nil {
		t.Fatal(err)
	}
	if got := creds.Environ([]string{"AWS_SESSION_TOKEN=ambient"}); !slices.Equal(got, []string{"AWS_ACCESS_KEY_ID=AKIAEXAMPLE", "AWS_SECRET_ACCESS_KEY=aws-secret-key"}) {
		t.Errorf("Environ = %q", got)
	}
}

// FR-004: a generated user name and password come from one read.
func TestFetchReadsAPathOnce(t *testing.T) {
	n := 0
	f := newFake(t, func(string) reply {
		n++
		return reply{out: fmt.Sprintf(`{"data":{"username":"user-%d","password":"pass-%d"}}`, n, n)}
	})
	creds, err := f.Fetch(t.Context(), []Binding{
		bind(t, "U", "vault:database/creds/app#username"), bind(t, "P", "vault:database/creds/app#password"), bind(t, "Q", "vault:database/creds/other#password"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"U=user-1", "P=pass-1", "Q=pass-2"}; !slices.Equal(creds.Env, want) {
		t.Errorf("env %q, want %q", creds.Env, want)
	}
}

// FR-016: every way a provider fails has its own words, and none of the
// provider's.
func TestFetchFailures(t *testing.T) {
	const leak = "leaked-response-text"
	session := func(cmd string) string {
		return fmt.Sprintf("the session has ended or was never started; sign in with %q", cmd)
	}
	const denied, missing = "access was denied", "it was not found"
	cases := []struct{ from, stderr, want string }{
		{awsRef, "Error loading SSO Token: Token for x does not exist", session("aws sso login --profile prod")},
		{awsRef, "Error when retrieving token from sso: Token has expired and refresh failed", session("aws sso login --profile prod")},
		{awsRef, "An error occurred (ForbiddenException) when calling GetRoleCredentials: No access", denied},
		{awsRef, "The config profile (prod) could not be found", missing},
		{vRef, "Code: 403. Errors:\n\n* permission denied\n* invalid token", session("vault login")},
		{vRef, "Code: 400. Errors:\n\n* missing client token", session("vault login")},
		{vRef, "Code: 403. Errors:\n\n* 1 error occurred:\n\t* permission denied", denied},
		{vRef, "No value found at kv/app", missing},
		{opRef, "[ERROR] You are not currently signed in. Please run `op signin --help`", session("op signin")},
		{opRef, "[ERROR] 403: Forbidden", denied},
		{opRef, `[ERROR] could not read secret: "db" isn't an item in the "Prod" vault`, missing},
		{gcpRef, "ERROR: You do not currently have an active account selected.", session("gcloud auth login")},
		{gcpRef, "ERROR: PERMISSION_DENIED: Permission 'secretmanager.versions.access' denied for resource 'x' (or it may not exist).", denied},
		{gcpRef, "ERROR: NOT_FOUND: Secret [x] not found or has no versions.", missing},
		{vRef, "Get https://vault: connection refused", "vault failed (exit status -1)"},
	}
	for _, c := range cases {
		f := newFake(t, func(string) reply { return reply{out: leak, err: c.stderr + " " + leak, fail: true} })
		_, err := f.Fetch(t.Context(), []Binding{bind(t, "X", c.from)})
		if want := "secret X (" + c.from + "): " + c.want; err == nil || err.Error() != want {
			t.Errorf("%s\n got %v\nwant %s", c.stderr, err, want)
		}
	}
}

func TestFetchRefusesAnswers(t *testing.T) {
	const unreadable = "could not be read"
	past, soon := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), time.Now().Add(30*time.Second).UTC().Format(time.RFC3339)
	cases := []struct{ name, from, out, want string }{
		{"aws text", awsRef, "secret-text", unreadable},
		{"aws no key", awsRef, `{"Version":1,"AccessKeyId":"AKIAEXAMPLE"}`, unreadable},
		{"aws bad end", awsRef, awsJSON("tomorrow"), unreadable},
		{"aws expired", awsRef, awsJSON(past), "has expired or ends within a minute"},
		{"aws soon", awsRef, awsJSON(soon), "has expired or ends within a minute"},
		{"aws short key", awsRef, `{"Version":1,"AccessKeyId":"AKIAEXAMPLE","SecretAccessKey":"abc"}`, "too short to be masked"},
		{"vault text", vRef, "secret-text", unreadable},
		{"vault no field", vRef, `{"data":{"user":"secret-text"}}`, `it has no field "password"`},
		{"vault deleted", "vault:secret/data/app#password", `{"data":{"data":null,"metadata":{}}}`, `it has no field "password"`},
		{"vault object", vRef, `{"data":{"password":{"a":"secret-text"}}}`, `its field "password" is not text`},
		{"vault short lease", vRef, `{"lease_id":"","data":{"password":""}}`, "the value is empty"},
		{"gcp text", gcpRef, "secret-text", unreadable},
		{"gcp not base64", gcpRef, `{"payload":{"data":"secret text"}}`, unreadable},
		{"gcp empty", gcpRef, `{"payload":{}}`, "the value is empty"},
		{"zero byte", opRef, "secret\x00text", "contains a zero byte"},
		{"short", opRef, "abc", "too short to be masked"},
		{"short lines", opRef, "abc\ndef\n", "too short to be masked"},
		{"long", opRef, strings.Repeat("x", maxValue+1), "too long for a variable"},
		{"endless", opRef, strings.Repeat("x", maxOutput+1), "too long for a variable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, func(string) reply { return reply{out: c.out} })
			_, err := f.Fetch(t.Context(), []Binding{bind(t, "X", c.from)})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
			if strings.Contains(err.Error(), "secret-text") {
				t.Errorf("the error has the answer: %v", err)
			}
		})
	}
}

func TestFetchProgramNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := (&Fetcher{}).Fetch(t.Context(), []Binding{bind(t, "X", vRef)})
	if err == nil || !strings.Contains(err.Error(), "the vault program was not found on the PATH") {
		t.Errorf("error = %v", err)
	}
}

// FR-014: a program a task could have written is not run, also behind a link.
func TestFetchProgramInsideTheProject(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: `{"data":{"password":"s3cret"}}`} })
	dir := os.Getenv("PATH")
	f.Project = dir
	fetch := func() error {
		_, err := f.Fetch(t.Context(), []Binding{bind(t, "X", vRef)})
		return err
	}
	if err := fetch(); err == nil || !strings.Contains(err.Error(), "vault was found inside the project") {
		t.Errorf("error = %v", err)
	}
	link := filepath.Join(t.TempDir(), "bin")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	t.Setenv("PATH", link)
	if err := fetch(); err == nil || !strings.Contains(err.Error(), "inside the project") {
		t.Errorf("behind a link: %v", err)
	}
	f.Project = t.TempDir()
	if err := fetch(); err != nil || len(f.calls) != 1 {
		t.Errorf("another project: %v, calls %q", err, f.calls)
	}
}

func TestFetchTimeoutAndCancellation(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{hang: true} })
	b := []Binding{bind(t, "X", vRef)}
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := f.Fetch(t.Context(), b)
		if err == nil || !strings.Contains(err.Error(), "vault did not answer within 30s") || time.Since(start) != fetchTimeout {
			t.Errorf("after %s: %v", time.Since(start), err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		if _, err := f.Fetch(ctx, b); !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled: %v", err)
		}
	})
}

// The default runner, and a program that cannot be started.
func TestFetchWithoutARunner(t *testing.T) {
	installPrograms(t, "vault") // an empty file
	_, err := (&Fetcher{}).Fetch(t.Context(), []Binding{bind(t, "X", vRef)})
	if err == nil {
		t.Error("an empty program gave a secret")
	}
}

func TestEnvironOfNothing(t *testing.T) {
	var c *Credentials
	env := []string{"A=1"}
	if got := c.Environ(env); !slices.Equal(got, env) {
		t.Errorf("Environ = %q", got)
	}
	c.Release(t.Context())
}

// exec copies a program's output with io.Copy, which has to meet the cap too.
func TestCappedUnderCopy(t *testing.T) {
	var c capped
	n, err := io.Copy(&c, strings.NewReader(strings.Repeat("x", 3*maxOutput)))
	if err != nil || n != 3*maxOutput || c.buf.Len() != maxOutput {
		t.Errorf("copied %d (%v), kept %d", n, err, c.buf.Len())
	}
}

// FR-014: what the program itself starts is not taken from the project.
func TestFetchPathHasNoProjectDirectory(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: `{"data":{"password":"s3cret"}}`} })
	f.Project = t.TempDir()
	outside, sep := os.Getenv("PATH"), string(filepath.ListSeparator)
	f.Env = []string{"A=1", "PATH=" + filepath.Join(f.Project, ".venv", "bin") + sep + outside + sep + f.Project}
	before := slices.Clone(f.Env)
	if _, err := f.Fetch(t.Context(), []Binding{bind(t, "X", vRef)}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"A=1", "PATH=" + outside}; !slices.Equal(f.envs[0], want) {
		t.Errorf("env %q, want %q", f.envs[0], want)
	}
	if !slices.Equal(f.Env, before) {
		t.Errorf("the Fetcher's environment changed: %q", f.Env)
	}
}

// The same for the Python gcloud runs with and the modules it loads.
func TestFetchPythonIsNotOfTheProject(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: `{"payload":{"data":"czNjcmV0"}}`} })
	f.Project = t.TempDir()
	outside, sep := t.TempDir(), string(filepath.ListSeparator)
	f.Env = []string{"PYTHONPATH=" + filepath.Join(f.Project, "src") + sep + outside, "CLOUDSDK_PYTHON=" + filepath.Join(f.Project, ".venv", "bin", "python")}
	if _, err := f.Fetch(t.Context(), []Binding{bind(t, "X", gcpRef)}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"PYTHONPATH=" + outside, "CLOUDSDK_PYTHON="}; !slices.Equal(f.envs[0], want) {
		t.Errorf("env %q, want %q", f.envs[0], want)
	}
}

// Without a home directory the program does not run in the project either.
func TestFetchWithoutAHome(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: `{"data":{"password":"s3cret"}}`} })
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, err := f.Fetch(t.Context(), []Binding{bind(t, "X", vRef)}); err != nil {
		t.Fatal(err)
	}
	if want := os.Getenv("PATH"); f.dirs[0] != want {
		t.Errorf("the program runs in %q, want %q", f.dirs[0], want)
	}
}

func TestIsAWSVariable(t *testing.T) {
	for name, want := range map[string]bool{
		"AWS_PROFILE": true, "AWS_BEARER_TOKEN_BEDROCK": true, "AWS_REGION": false, "AWS_BEARER_TOKEN_": false, "BEDROCK": false,
		"aws_session_token": runtime.GOOS == "windows", "aws_bearer_token_bedrock": runtime.GOOS == "windows",
	} {
		if got := IsAWSVariable(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// FR-014: a relative directory means another one where the program runs.
func TestFetchPathHasNoRelativeDirectory(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: `{"payload":{"data":"czNjcmV0"}}`} })
	f.Project = t.TempDir()
	outside, sep := os.Getenv("PATH"), string(filepath.ListSeparator)
	f.Env = []string{
		"PATH=" + strings.Join([]string{"checkout/bin", outside, ".", ""}, sep),
		"PYTHONPATH=src",
		"CLOUDSDK_PYTHON=" + filepath.Join("bin", "python"),
		"CLOUDSDK_PYTHON=python3",
	}
	if _, err := f.Fetch(t.Context(), []Binding{bind(t, "X", gcpRef)}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"PATH=" + outside, "PYTHONPATH=", "CLOUDSDK_PYTHON=", "CLOUDSDK_PYTHON=python3"}; !slices.Equal(f.envs[0], want) {
		t.Errorf("env %q, want %q", f.envs[0], want)
	}
}

// A home inside the project, or a relative one, is not where it runs.
func TestFetchHomeInsideTheProject(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: `{"data":{"password":"s3cret"}}`} })
	f.Project = t.TempDir()
	for i, home := range []string{f.Project, filepath.Join(f.Project, "home"), "home"} {
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		if _, err := f.Fetch(t.Context(), []Binding{bind(t, "X", vRef)}); err != nil {
			t.Fatal(err)
		}
		if want := os.Getenv("PATH"); f.dirs[i] != want {
			t.Errorf("home %q: runs in %q, want %q", home, f.dirs[i], want)
		}
	}
}

// A task can replace a link in the project, wherever it leads.
func TestFetchProgramLinkInsideTheProject(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{} })
	outside := os.Getenv("PATH")
	f.Project = t.TempDir()
	name := "vault"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.Symlink(filepath.Join(outside, name), filepath.Join(f.Project, name)); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	link := filepath.Join(t.TempDir(), "bin")
	if err := os.Symlink(f.Project, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", link)
	if _, err := f.Fetch(t.Context(), []Binding{bind(t, "X", vRef)}); err == nil || !strings.Contains(err.Error(), "inside the project") {
		t.Errorf("error = %v", err)
	}
}

// Both ends of a chain of links are outside the project, and a task can still
// replace the link in the middle.
func TestFetchProgramLinkThroughTheProject(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{} })
	outside := os.Getenv("PATH")
	f.Project = t.TempDir()
	name := "vault"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.Symlink(filepath.Join(outside, name), filepath.Join(f.Project, name)); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	bin := t.TempDir()
	if err := os.Symlink(filepath.Join(f.Project, name), filepath.Join(bin, name)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if _, err := f.Fetch(t.Context(), []Binding{bind(t, "X", vRef)}); err == nil || !strings.Contains(err.Error(), "inside the project") {
		t.Errorf("error = %v", err)
	}
	loop := filepath.Join(bin, "loop")
	if err := os.Symlink("loop", loop); err != nil {
		t.Fatal(err)
	}
	if !f.inProject(loop) {
		t.Error("a link that leads nowhere was found outside the project")
	}
}
