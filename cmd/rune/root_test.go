package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"

	"github.com/rune-task-runner/rune/internal/cli"
)

// execRoot runs the root command in dir with a stub upgrade and reports how
// often the stub ran.
func execRoot(t *testing.T, dir string, args ...string) (stdout, stderr string, calls int, err error) {
	t.Helper()
	t.Chdir(dir)
	var opts cli.Options
	root := newRootCmd(&opts, "1.2.3", "abc", func(context.Context, *cli.Options) error {
		calls++
		return nil
	})
	root.AddCommand(newVersionCmd(&opts))
	applyHelp(root)
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(args)
	err = root.ExecuteContext(context.Background())
	return out.String(), errb.String(), calls, err
}

func TestSelfUpgradeRunsBeforeRunefileDiscovery(t *testing.T) {
	empty := t.TempDir()
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "Runefile"), []byte("}{\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	needsNewer := t.TempDir()
	if err := os.WriteFile(filepath.Join(needsNewer, "Runefile"), []byte("set minimum_version := \"99.0.0\"\n\nbuild:\n    echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"no Runefile": empty, "broken Runefile": broken, "Runefile needs newer rune": needsNewer} {
		stdout, stderr, calls, err := execRoot(t, dir, "--self-upgrade")
		if err != nil {
			t.Errorf("%s: err = %v", name, err)
		}
		if calls != 1 {
			t.Errorf("%s: upgrade ran %d times, want 1", name, calls)
		}
		if stdout != "" || stderr != "" {
			t.Errorf("%s: unexpected output: stdout %q, stderr %q", name, stdout, stderr)
		}
	}
}

// The root command enforces the rule itself, for callers that do not run
// the pre-dispatch check in main.
func TestRootRejectsSelfUpgradeCombinations(t *testing.T) {
	for _, args := range [][]string{
		{"--self-upgrade", "build"},
		{"--self-upgrade", "--list"},
		{"--dry-run", "--self-upgrade"},
		{"--self-upgrade", "--", "build"},
	} {
		_, _, calls, err := execRoot(t, t.TempDir(), args...)
		var ue *cli.UsageError
		if !errors.As(err, &ue) || calls != 0 {
			t.Errorf("%v: err = %v, upgrade ran %d times; want a usage error and no upgrade", args, err, calls)
		}
	}
	if _, _, calls, err := execRoot(t, t.TempDir(), "--color", "never", "--self-upgrade"); err != nil || calls != 1 {
		t.Errorf("--color with --self-upgrade: err %v, upgrade ran %d times, want 1", err, calls)
	}
}

// The message names the first conflicting flag as typed, not alphabetically.
func TestSelfUpgradeConflictNamesFirstTyped(t *testing.T) {
	tests := map[string][]string{
		"--yes":     {"--self-upgrade", "--yes", "--list"},
		"--quiet":   {"--quiet", "--self-upgrade", "--dry-run"},
		"--file":    {"--self-upgrade", "-f", "x", "--dry-run"},
		"--summary": {"--color", "never", "--summary", "--choose", "--self-upgrade"},
	}
	for want, args := range tests {
		err := selfUpgradeConflict(args)
		if err == nil || err.Error() != "--self-upgrade cannot be combined with "+want {
			t.Errorf("%v: err = %v, want %s named", args, err, want)
		}
	}
}

func TestMentionsSelfUpgrade(t *testing.T) {
	yes := [][]string{{"--self-upgrade"}, {"--list", "--self-upgrade"}, {"--self-upgrade=true"}, {"build", "--self-upgrade"}}
	no := [][]string{nil, {"build"}, {"--list"}, {"--self-upgrades"}, {"-self-upgrade"}, {"self-upgrade"}}
	for _, args := range yes {
		if !mentionsSelfUpgrade(args) {
			t.Errorf("%v: not recognised", args)
		}
	}
	for _, args := range no {
		if mentionsSelfUpgrade(args) {
			t.Errorf("%v: wrongly recognised", args)
		}
	}
}

func TestWithoutFlagUpgradeNeverRuns(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte("build:\n    echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--list"}, {"--dry-run", "build"}, {"version"}} {
		if _, _, calls, err := execRoot(t, dir, args...); err != nil || calls != 0 {
			t.Errorf("%v: err %v, upgrade ran %d times, want 0", args, err, calls)
		}
	}
}

func TestHelpListsSelfUpgrade(t *testing.T) {
	stdout, _, calls, err := execRoot(t, t.TempDir(), "--help")
	if err != nil || calls != 0 {
		t.Fatalf("--help: err %v, calls %d", err, calls)
	}
	var line string
	for l := range strings.Lines(stdout) {
		if strings.Contains(l, "--self-upgrade") {
			line = l
		}
	}
	if !strings.Contains(line, "upgrade this rune to the latest stable release; runs no task") {
		t.Errorf("help line for --self-upgrade = %q", line)
	}
}

func TestSelfUpgradeConflict(t *testing.T) {
	allowed := [][]string{
		{"--self-upgrade"},
		{"--self-upgrade", "--color", "never"},
		{"--color=always", "--self-upgrade"},
		{"--self-upgrade", "--self-upgrade"},
		{"--self-upgrade", "--help"},
		{"-h", "--self-upgrade"},
		// The flag is not set at root level: nothing to object to.
		{},
		{"build"},
		{"deploy", "--self-upgrade"},
		{"deploy", "--", "--self-upgrade"},
		{"--", "--self-upgrade"},
		{"serve", "--self-upgrade"},
		{"--list"},
		{"--no-such-flag"},
		{"--no-such-flag", "--self-upgrade"},
	}
	for _, args := range allowed {
		if err := selfUpgradeConflict(args); err != nil {
			t.Errorf("%v: err = %v, want nil", args, err)
		}
	}

	conflicts := map[string][][]string{
		"task arguments": {
			{"--self-upgrade", "build"},
			{"--self-upgrade", "X=1"},
			{"--self-upgrade", "--", "build"},
			{"--self-upgrade", "serve"},
			{"--color", "never", "--self-upgrade", "build"},
		},
		"--list":           {{"--self-upgrade", "--list"}, {"--list", "--self-upgrade"}},
		"--version":        {{"--self-upgrade", "--version"}, {"--version", "--self-upgrade"}},
		"--dry-run":        {{"--self-upgrade", "--dry-run"}, {"--dry-run", "--self-upgrade"}},
		"--summary":        {{"--self-upgrade", "--summary"}},
		"--dump":           {{"--self-upgrade", "--dump"}},
		"--format":         {{"--self-upgrade", "--format", "json"}, {"--format=json", "--self-upgrade"}},
		"--fmt":            {{"--self-upgrade", "--fmt"}},
		"--watch":          {{"--self-upgrade", "--watch"}},
		"--choose":         {{"--self-upgrade", "--choose"}},
		"--clear-cache":    {{"--self-upgrade", "--clear-cache"}},
		"--file":           {{"--self-upgrade", "--file", "x"}, {"-f", "x", "--self-upgrade"}},
		"--set":            {{"--self-upgrade", "--set", "A=1"}},
		"--yes":            {{"--self-upgrade", "--yes"}},
		"--quiet":          {{"--self-upgrade", "--quiet"}},
		"--ignore-version": {{"--self-upgrade", "--ignore-version"}},
	}
	for what, cases := range conflicts {
		for _, args := range cases {
			err := selfUpgradeConflict(args)
			var ue *cli.UsageError
			want := "--self-upgrade cannot be combined with " + what
			if !errors.As(err, &ue) || err.Error() != want {
				t.Errorf("%v: err = %v, want usage error %q", args, err, want)
			}
		}
	}
}

// A flag added to the root command later must conflict unless someone
// decides otherwise here.
func TestEveryRootFlagConflictsWithSelfUpgrade(t *testing.T) {
	var opts cli.Options
	root := newRootCmd(&opts, "", "", nil)
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	exempt := map[string]bool{"self-upgrade": true, "color": true, "help": true}
	check := func(f *pflag.Flag) {
		if exempt[f.Name] {
			return
		}
		args := []string{"--self-upgrade", "--" + f.Name}
		switch f.Value.Type() {
		case "bool":
		case "duration":
			// An invalid value is a parse error, which the probe leaves to
			// the real dispatch.
			args = append(args, "1h")
		default:
			args = append(args, "x")
		}
		if err := selfUpgradeConflict(args); err == nil {
			t.Errorf("--%s can be combined with --self-upgrade", f.Name)
		}
	}
	root.Flags().VisitAll(check)
	root.PersistentFlags().VisitAll(check)
}

// Spec 053: the two ways Rune starts itself are handled before the command
// line is parsed, and nothing else is.
func TestInternalCommand(t *testing.T) {
	ctx := context.Background()
	if code, handled := internalCommand(ctx, []string{cli.SandboxProbeArg}); !handled || code != cli.ExitSuccess {
		t.Errorf("the probe: code %d, handled %v", code, handled)
	}
	for _, args := range [][]string{nil, {}, {"build"}, {cli.SandboxProbeArg, "x"}, {"mcp", cli.SandboxWorkerArg}} {
		if _, handled := internalCommand(ctx, args); handled {
			t.Errorf("%v was handled", args)
		}
	}
	if got := run([]string{cli.SandboxProbeArg}); got != cli.ExitSuccess {
		t.Errorf("run(--sandbox-probe) = %d", got)
	}
}

// The sandbox's mode reaches the options from the environment, as the audit
// log's directory does.
func TestRootReadsSandboxEnvironment(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte("build:\n    @echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("RUNE_SANDBOX", "off")
	var opts cli.Options
	root := newRootCmd(&opts, "1.2.3", "abc", nil)
	addCommands(root, &opts)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"version"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if opts.SandboxEnv != "off" {
		t.Errorf("SandboxEnv = %q", opts.SandboxEnv)
	}
}

// The CI signing key is read once and leaves the environment before any
// command runs, so no task, hook or child process inherits it (spec 060).
func TestRootTakesReceiptKeyOutOfEnvironment(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte("build:\n    @echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("RUNE_RECEIPT_KEY", "pem-text")
	var opts cli.Options
	root := newRootCmd(&opts, "1.2.3", "abc", nil)
	addCommands(root, &opts)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"version"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if opts.ReceiptKey != "pem-text" {
		t.Errorf("ReceiptKey = %q", opts.ReceiptKey)
	}
	if _, set := os.LookupEnv("RUNE_RECEIPT_KEY"); set {
		t.Error("RUNE_RECEIPT_KEY is still in the environment")
	}
	if opts.Commit != "abc" {
		t.Errorf("Commit = %q", opts.Commit)
	}
}

// Spec 061: the reuse flags reach the options on the run command and on
// ci run; --reuse-max-age needs --reuse-key and a positive duration; the
// agent servers do not take them.
func TestReuseFlags(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte("build:\n    @echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	exec := func(args ...string) (cli.Options, error) {
		var opts cli.Options
		root := newRootCmd(&opts, "1.2.3", "abc", nil)
		addCommands(root, &opts)
		root.SetOut(&bytes.Buffer{})
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(args)
		return opts, root.ExecuteContext(context.Background())
	}

	var opts cli.Options
	newRootCmd(&opts, "1.2.3", "abc", nil)
	if opts.ReuseMaxAge != 24*time.Hour || opts.ReuseKeys != nil {
		t.Errorf("defaults: %v %v", opts.ReuseMaxAge, opts.ReuseKeys)
	}
	for _, prefix := range [][]string{nil, {"ci", "run"}} {
		args := append(slices.Clone(prefix), "--reuse-key", "a.pub", "--reuse-key", "b.pub", "--reuse-max-age", "2h", "build")
		got, _ := exec(args...)
		if !slices.Equal(got.ReuseKeys, []string{"a.pub", "b.pub"}) || got.ReuseMaxAge != 2*time.Hour {
			t.Errorf("%v: keys %v age %v", prefix, got.ReuseKeys, got.ReuseMaxAge)
		}
		args = append(slices.Clone(prefix), "--reuse-identity", "a", "--reuse-identity", "b",
			"--reuse-identity-regexp", "c.*", "--reuse-issuer", "https://i.example", "--reuse-max-age", "2h", "build")
		got, err := exec(args...)
		if !slices.Equal(got.ReuseIdentities, []string{"a", "b"}) || !slices.Equal(got.ReuseIdentityRegexps, []string{"c.*"}) ||
			got.ReuseIssuer != "https://i.example" || got.ReuseMaxAge != 2*time.Hour || cli.CodeFor(err) == cli.ExitUsage && strings.Contains(err.Error(), "--reuse-max-age") {
			t.Errorf("%v: identities %v %v %q age %v: %v", prefix, got.ReuseIdentities, got.ReuseIdentityRegexps, got.ReuseIssuer, got.ReuseMaxAge, err)
		}
		for flags, want := range map[string]string{
			"--reuse-max-age 1h":                    "--reuse-max-age needs --reuse-key, --reuse-identity or --reuse-identity-regexp",
			"--reuse-key a.pub --reuse-max-age 0":   "--reuse-max-age must be a positive duration, such as 24h",
			"--reuse-key a.pub --reuse-max-age -1h": "--reuse-max-age must be a positive duration, such as 24h",
		} {
			args := append(slices.Clone(prefix), strings.Fields(flags)...)
			_, err := exec(append(args, "build")...)
			if cli.CodeFor(err) != cli.ExitUsage || err.Error() != want {
				t.Errorf("%v %s: %v", prefix, flags, err)
			}
		}
	}
	if _, err := exec("serve", "--reuse-key", "a.pub"); err == nil || !strings.Contains(err.Error(), "unknown flag") {
		t.Errorf("serve took --reuse-key: %v", err)
	}
}

// Spec 062: with keyless signing on, the signer, the identity token and the
// means to request one leave the environment before any command runs, so no
// task can sign as this job; otherwise the token variables stay.
func TestReadSigningEnv(t *testing.T) {
	tokenVars := map[string]string{
		"SIGSTORE_ID_TOKEN":              "id-token",
		"ACTIONS_ID_TOKEN_REQUEST_URL":   "https://token.example/?api-version=2.0",
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN": "request-token",
	}
	setAll := func(signer string) {
		t.Setenv("RUNE_RECEIPT_SIGNER", signer)
		for name, value := range tokenVars {
			t.Setenv(name, value)
		}
	}

	setAll("sigstore")
	var opts cli.Options
	if err := readSigningEnv(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.ReceiptSigner != "sigstore" || opts.IDToken != "id-token" ||
		opts.GitHubTokenURL != tokenVars["ACTIONS_ID_TOKEN_REQUEST_URL"] || opts.GitHubTokenRequest != "request-token" {
		t.Fatalf("options %+v", opts)
	}
	for _, name := range []string{"RUNE_RECEIPT_SIGNER", "SIGSTORE_ID_TOKEN", "ACTIONS_ID_TOKEN_REQUEST_URL", "ACTIONS_ID_TOKEN_REQUEST_TOKEN"} {
		if _, set := os.LookupEnv(name); set {
			t.Errorf("keyless: %s is still in the environment", name)
		}
	}

	// Another signer is refused later, where the signer is prepared; the
	// variable still leaves, and the token variables stay for the tasks.
	setAll("other")
	opts = cli.Options{}
	if err := readSigningEnv(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.ReceiptSigner != "other" || opts.IDToken != "" || opts.GitHubTokenURL != "" {
		t.Fatalf("other signer: %+v", opts)
	}
	if _, set := os.LookupEnv("RUNE_RECEIPT_SIGNER"); set {
		t.Error("other signer: RUNE_RECEIPT_SIGNER is still in the environment")
	}
	for name, value := range tokenVars {
		if os.Getenv(name) != value {
			t.Errorf("other signer: %s was changed", name)
		}
	}

	// Without the signer nothing changes.
	t.Setenv("RUNE_RECEIPT_SIGNER", "")
	if err := os.Unsetenv("RUNE_RECEIPT_SIGNER"); err != nil {
		t.Fatal(err)
	}
	opts = cli.Options{}
	if err := readSigningEnv(&opts); err != nil || opts.ReceiptSigner != "" || opts.IDToken != "" {
		t.Fatalf("off: %+v %v", opts, err)
	}
	for name, value := range tokenVars {
		if os.Getenv(name) != value {
			t.Errorf("off: %s was changed", name)
		}
	}
}

// The root command reads the signing variables before any command, and
// gives the options a Sigstore source only in test builds that ask for one.
func TestRootReadsSigningEnvironment(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte("build:\n    @echo hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("RUNE_RECEIPT_SIGNER", "sigstore")
	t.Setenv("SIGSTORE_ID_TOKEN", "id-token")
	var opts cli.Options
	root := newRootCmd(&opts, "1.2.3", "abc", nil)
	addCommands(root, &opts)
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"version"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if opts.ReceiptSigner != "sigstore" || opts.IDToken != "id-token" {
		t.Fatalf("options %+v", opts)
	}
	if _, set := os.LookupEnv("SIGSTORE_ID_TOKEN"); set {
		t.Error("SIGSTORE_ID_TOKEN is still in the environment")
	}
	if opts.Sigstore != nil {
		t.Error("a released build has a Sigstore source other than the public one")
	}
}
