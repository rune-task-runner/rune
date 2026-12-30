package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/rune-task-runner/rune/internal/config"
	"github.com/rune-task-runner/rune/internal/receipt"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/internal/style"
)

// errorf is a thin wrapper kept package-local so error construction is uniform.
func errorf(format string, args ...any) error { return fmt.Errorf(format, args...) }

// themeStdout builds the styling theme for stdout surfaces (--list, --help).
func (o Options) themeStdout() style.Theme { return style.New(o.ColorStdout, o.Stdout) }

// themeStderr builds the styling theme for stderr surfaces (status/echo/cache,
// diagnostics).
func (o Options) themeStderr() style.Theme { return style.New(o.ColorStderr, o.Stderr) }

// Options carries the resolved global CLI flags and I/O streams for one
// invocation. main.go populates it from cobra and passes it to Run.
type Options struct {
	File       string // -f/--file
	List       bool   // --list
	DryRun     bool   // --dry-run
	Summary    bool   // --summary
	Dump       bool   // --dump
	DumpFormat string // --format (with --dump)
	Set        []string
	Watch      bool
	Choose     bool
	Yes        bool
	Quiet      bool
	Fmt        bool
	ClearCache bool

	// IgnoreVersion bypasses the Runefile's minimum_version gate for this run
	// (the CLI-only --ignore-version flag). It is never settable from a Runefile.
	IgnoreVersion bool
	// MCPAllowIgnoreVersion lets the MCP/agent server run despite an unmet
	// minimum_version. It is an operator-only opt (a `rune serve` flag), disabled
	// by default, and never settable from a Runefile.
	MCPAllowIgnoreVersion bool
	// MCPAllowDestructive holds the raw --allow-destructive values: the
	// [confirm] tasks the operator lets agents run. It is an operator-only
	// `rune serve` flag, never settable from a Runefile; ServeMCP splits and
	// validates it (spec 031).
	MCPAllowDestructive []string
	// MCPAllow holds the raw --allow values: the tasks rune serve exposes
	// as tools. Only ServeMCP reads it.
	MCPAllow []string
	// MCPAllowSecret holds the raw --allow-secret values: the secrets a task
	// may fetch when an agent runs it, each TASK=REFERENCE (spec 067).
	MCPAllowSecret []string

	// MCPDeny holds the raw --deny values: the tasks rune serve hides from
	// agents. Only ServeMCP reads it.
	MCPDeny []string
	// MCPOutputLimit is the raw --output-limit value: the size that caps each
	// of stdout and stderr in a tool result. Nil means the flag was not given,
	// which an empty value is not. Only ServeMCP reads it (spec 042).
	MCPOutputLimit *string
	// AuditDir is RUNE_AUDIT_DIR: the directory the audit logs live under.
	// Empty means the user's state directory. AuditRetention is the raw
	// RUNE_AUDIT_RETENTION_DAYS. Servers and `rune log` read them (spec 052).
	AuditDir       string
	AuditRetention string
	// MCPSandbox is the raw --sandbox value: whether rune serve confines the
	// tasks agents call. Nil means the flag was not given, and SandboxEnv
	// decides. SandboxEnv is RUNE_SANDBOX, which the endpoint of an (agent)
	// task reads as well. Neither is settable from a Runefile: a task could
	// edit that (spec 053).
	MCPSandbox *string
	SandboxEnv string
	// MCPNoReload is --no-reload: rune serve keeps the tasks it read at
	// start and watches no file. Only ServeMCP reads it (spec 043).
	MCPNoReload bool
	// MCPServiceLease is --service-lease: how long an HTTP session keeps its
	// services without a request. Zero means the server's default. Only
	// ServeMCP reads it (spec 064).
	MCPServiceLease time.Duration
	// ReceiptKey is RUNE_RECEIPT_KEY, the PEM private key receipts are
	// signed with in CI. cmd/rune removes the variable from the process
	// environment once it is read, so no task inherits it (spec 060).
	ReceiptKey string
	// ReceiptSigner is RUNE_RECEIPT_SIGNER: SignerSigstore signs receipts
	// keylessly (spec 062). With it, IDToken is SIGSTORE_ID_TOKEN, and
	// GitHubTokenURL and GitHubTokenRequest are GitHub Actions'
	// ACTIONS_ID_TOKEN_REQUEST_URL and ACTIONS_ID_TOKEN_REQUEST_TOKEN.
	// cmd/rune removes them from the process environment once read, so no
	// task can sign as the job.
	ReceiptSigner      string
	IDToken            string
	GitHubTokenURL     string
	GitHubTokenRequest string
	// Sigstore gives the Sigstore instance keyless receipts are signed with
	// and checked against; signing false asks only for its trusted root. Nil
	// means the public instance; only test builds set it (spec 062).
	Sigstore func(ctx context.Context, signing bool) (*receipt.Sigstore, error)
	// ReuseKeys are the --reuse-key files: the public keys whose receipts
	// may stand in for a run of a [reuse] task. ReuseMaxAge is
	// --reuse-max-age, the oldest such receipt; zero means
	// DefaultReuseMaxAge. Only the command line sets them, never a Runefile
	// (spec 061).
	ReuseKeys   []string
	ReuseMaxAge time.Duration
	// ReuseIdentities (--reuse-identity), ReuseIdentityRegexps
	// (--reuse-identity-regexp) and ReuseIssuer (--reuse-issuer) trust
	// keyless receipts for reuse, as ReuseKeys trusts keys (spec 062).
	ReuseIdentities      []string
	ReuseIdentityRegexps []string
	ReuseIssuer          string

	// Resolved per-stream color decisions (see cmd/rune): ColorStdout gates
	// --list and --help (which write to stdout); ColorStderr gates Rune's own
	// messages — status/echo/cache lines and diagnostics — on stderr.
	ColorStdout bool
	ColorStderr bool
	Version     string
	Commit      string // the build's commit, recorded in receipts
	Cwd         string
	Ctx         context.Context // cancelled on SIGINT (nil => Background)
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer

	// Commands are the reserved subcommand names (and aliases). They are used
	// only to enrich the "unknown task" error with a did-you-mean suggestion.
	Commands []string

	// nodeRun, when set, runs the bound invocations in place of
	// scheduler.Run: `rune ci run` runs one body this way (spec 059). Nil for
	// every other command.
	nodeRun func(e *engine, invs []scheduler.Invocation) error
	// noBody is set by `rune ci run --key`, which runs no body: no receipt
	// is signed and none reused, so no signer or trust root is prepared.
	noBody bool
	// affected, when set, runs only the named tasks a change reaches
	// (`rune affected`, spec 065).
	affected *AffectedFlags
}

// ctx returns the invocation context, defaulting to Background.
func (o Options) ctx() context.Context {
	if o.Ctx != nil {
		return o.Ctx
	}
	return context.Background()
}

// Run executes one CLI invocation. args is everything after the global flags:
// VAR=VALUE overrides interleaved with task names and their arguments.
//
// The full pipeline (lex → parse → analyze → schedule → execute) is wired in
// run.go; this function resolves the Runefile and delegates.
func Run(opts Options, args []string) error {
	runefile, err := config.Resolve(opts.File, opts.Cwd)
	if err != nil {
		return &UsageError{Err: err}
	}
	if opts.Choose {
		return chooseAndRun(opts, runefile, args)
	}
	if opts.Watch {
		return watch(opts, runefile, args)
	}
	return execute(opts, runefile, args)
}
