package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/rune-task-runner/rune/internal/cli"
)

// newServeCmd builds the `serve` command (aliased `mcp`): it starts the MCP
// server over stdio by default, or Streamable HTTP with --http. It replaces the
// hand-rolled argument loop that previously lived in main.go.
func newServeCmd(opts *cli.Options) *cobra.Command {
	var (
		useHTTP      bool
		addr         string
		tokenFile    string
		mcpFlag      bool
		outputLimit  string
		sandboxMode  string
		serviceLease time.Duration
	)

	cmd := &cobra.Command{
		Use:     "serve",
		Aliases: []string{"mcp"},
		Short:   "Run the MCP server for agents and IDEs",
		Long: `Run the Model Context Protocol (MCP) server so agents and IDEs can call your
Runefile's non-private tasks as tools. Tasks restricted to another OS via
[linux]/[macos]/[windows]/[unix] are not exposed on this host.

By default the server speaks MCP over stdio. Use --http to serve over Streamable
HTTP, which additionally requires --token-file for bearer-token authentication.
The 'mcp' alias is shorthand for stdio serving.

The server serves the Runefile of the directory it is started in, or of the
nearest parent that has one. A client that starts the server somewhere else
names the Runefile with --file. Tasks then run in that Runefile's directory,
whatever directory the server was started in. Give an absolute path: a
relative one is read from the directory the server was started in.

The HTTP transport has no TLS. It listens on 127.0.0.1:7777 unless --addr names
another address. On a non-loopback address, such as 0.0.0.0:7777 or :7777, the
bearer token is sent in cleartext, and the server prints a warning when it
starts.

Tasks marked [confirm] are refused unless you name each one with
--allow-destructive; no option allows all of them. A client that can show an
MCP form request is asked to approve a call to any other [confirm] task, and
that call runs once on approval.

A task marked [secret] gets its credentials from a provider such as Vault when
it runs, with your own session. A call to one is refused unless you name each
task and reference with --allow-secret TASK=REFERENCE. What you allow holds
until the Runefile or its settings change; then restart the server.

Use --allow to expose only the tasks you name, and --deny to hide tasks. A
task named in both is hidden. A hidden task is not listed and cannot be
called, but the dependencies and hooks of an exposed task still run. A
[confirm] task needs --allow-destructive or an approval whichever of these
you set.

A tool result carries at most 64KiB of stdout and 64KiB of stderr. Longer
output keeps its beginning and its end around a "[truncated N bytes]" line.
A result holds the output twice, with the same limit on each: as text with
an "[exit N]" line, and as the structured fields exitCode, stdout, stderr
and fixSuggestion.
Use --output-limit to change the size, written as bytes or with a KiB or MiB
unit, from 1KiB to 1024MiB. A Runefile can set the same with
'set mcp_output_limit := "256KiB"'; the flag wins.

The tasks agents call run in a sandbox: a task has no network unless it is
marked [network], and it writes only inside the project. The sandbox needs
bubblewrap on Linux. Where it cannot work, on another system or on a host
without bubblewrap, every task call is refused. Use --sandbox off, or set
RUNE_SANDBOX=off, to run tasks without a sandbox: the server says so when it
starts, and every record in the audit log says so. The flag wins over the
variable.

The server follows the Runefile while it runs. When the Runefile, or a file
it imports or loads as a module, changes, the server loads it again and
tells connected agents that the tool list changed. A change that leaves the
Runefile invalid is reported on stderr and the previous tools stay. The
flags above keep their values. Use --no-reload to keep the tasks read at
start.

A task marked [service(ready="URL")] is four tools, TASK__start,
TASK__status, TASK__logs and TASK__stop, in place of one. A service belongs
to the session that started it and stops when that session ends: when the
input of a stdio server closes, or when an HTTP client ends its session.
An HTTP session idle for 30 minutes, with no request and no start in
progress, loses its services; --service-lease changes that time, from 1m
to 24h. Every service stops when
the server does.`,
		Example: `  rune mcp                                            # stdio (for local agents/IDEs)
  rune serve                                          # same as 'rune mcp'
  rune mcp -f /path/to/project/Runefile               # serve that Runefile from any directory
  rune mcp --allow-destructive clean                  # let agents run the [confirm] task 'clean'
  rune mcp --allow-secret deploy=aws-sso:prod         # let 'deploy' use the AWS profile 'prod'
  rune mcp --allow build,test                         # expose only 'build' and 'test'
  rune mcp --deny deploy                              # expose everything except 'deploy'
  rune mcp --output-limit 256KiB                      # return up to 256KiB of each stream
  rune mcp --no-reload                                # ignore Runefile changes while running
  rune mcp --sandbox off                              # run the tasks agents call without a sandbox
  rune serve --http --addr 127.0.0.1:7777 --token-file ./tok   # HTTP transport
  rune serve --http --token-file ./tok --service-lease 2h      # keep idle sessions' services for 2 hours`,
		// A task list is one comma-separated value. Without this, the names
		// after a space would be dropped and the tasks left exposed.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Read as "no flag", an empty value would serve whatever Runefile
			// is above the directory the client started the server in.
			if cmd.Flags().Changed("file") && opts.File == "" {
				return &cli.UsageError{Err: errors.New("--file needs a path")}
			}
			if err := validateServeFlags(useHTTP, addr, tokenFile); err != nil {
				return err
			}
			if err := validateServiceLease(useHTTP, cmd.Flags().Changed("service-lease"), serviceLease); err != nil {
				return err
			}
			opts.MCPServiceLease = serviceLease
			opts.MCPOutputLimit = givenFlag(cmd, "output-limit", outputLimit)
			opts.MCPSandbox = givenFlag(cmd, "sandbox", sandboxMode)
			_ = mcpFlag // MCP is the only protocol; --mcp is accepted for clarity.
			return cli.ServeMCP(*opts, useHTTP, addr, tokenFile)
		},
	}

	f := cmd.Flags()
	// Declared here, not inherited from the root: a server that inherited
	// the root's flags would accept --yes, which approves every [confirm]
	// task at once (spec 048).
	f.StringVarP(&opts.File, "file", "f", "", "serve this Runefile instead of the one found from the working directory")
	f.BoolVar(&useHTTP, "http", false, "serve over Streamable HTTP instead of stdio")
	f.StringVar(&addr, "addr", "", "HTTP listen address (with --http; default 127.0.0.1:7777)")
	f.StringVar(&tokenFile, "token-file", "", "bearer-token file for HTTP auth (with --http)")
	f.BoolVar(&mcpFlag, "mcp", false, "accepted for clarity; MCP is the only protocol")
	f.BoolVar(&opts.MCPAllowIgnoreVersion, "ignore-version", false, "serve even if the Runefile's minimum_version is unmet (operator opt-in)")
	f.StringArrayVar(&opts.MCPAllowDestructive, "allow-destructive", nil, "let agents run these [confirm] tasks (comma-separated, repeatable)")
	f.StringArrayVar(&opts.MCPAllowSecret, "allow-secret", nil, "let this task use this secret when an agent runs it: TASK=REFERENCE (repeatable)")
	f.StringArrayVar(&opts.MCPAllow, "allow", nil, "expose only these tasks to agents (comma-separated, repeatable)")
	f.StringArrayVar(&opts.MCPDeny, "deny", nil, "hide these tasks from agents (comma-separated, repeatable)")
	f.BoolVar(&opts.MCPNoReload, "no-reload", false, "keep the tasks read at start; do not reload when the Runefile changes")
	f.StringVar(&outputLimit, "output-limit", "", "cap each of stdout and stderr in a tool result (default 64KiB; such as 256KiB or 1MiB)")
	f.StringVar(&sandboxMode, "sandbox", "", "confine the tasks agents call: enforce (default) or off")
	f.DurationVar(&serviceLease, "service-lease", 0, "stop an HTTP session's services after it is idle this long (with --http; 1m to 24h, default 30m)")

	return cmd
}

// givenFlag returns the value of a string flag the command line set, or nil
// when it was left out. An empty value is then a mistake to report, not an
// absent flag.
func givenFlag(cmd *cobra.Command, name, value string) *string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	return &value
}

// validateServiceLease checks --service-lease: only with --http, and from 1
// minute to 24 hours (spec 064).
func validateServiceLease(useHTTP, given bool, lease time.Duration) error {
	switch {
	case !given:
		return nil
	case !useHTTP:
		return &cli.UsageError{Err: errors.New("--service-lease requires --http: a stdio session's services stop when its input closes")}
	case lease < time.Minute || lease > 24*time.Hour:
		return &cli.UsageError{Err: fmt.Errorf("--service-lease %s is outside 1m to 24h", lease)}
	}
	return nil
}

// validateServeFlags rejects HTTP-only flags supplied without --http. The
// complementary rule — HTTP requires a token file — is enforced inside
// cli.ServeMCP, so it is intentionally NOT duplicated here.
func validateServeFlags(useHTTP bool, addr, tokenFile string) error {
	if !useHTTP && (addr != "" || tokenFile != "") {
		return &cli.UsageError{Err: errors.New("--addr and --token-file require --http")}
	}
	return nil
}
