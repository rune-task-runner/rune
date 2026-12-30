package cli

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/runtime/agent"
	"github.com/rune-task-runner/rune/internal/runtime/shell"
	"github.com/rune-task-runner/rune/mcpserver"
)

// executeAgent runs an (agent) task: it interpolates the prompt body, starts an
// in-process MCP endpoint exposing the project's non-destructive tasks for the
// agent to call back into, drives the configured agent CLI, and writes the
// agent's final output to stdout. The agent's own stderr goes to stderr, as
// a confined agent's does.
func (e *engine) executeAgent(task *ast.Task, lines []shell.Line, dir string, env []string, stdout, stderr io.Writer) error {
	opts := agent.Options{
		AgentCmd: e.settings.AgentCmd,
		Dir:      dir,
		Env:      env,
		Stdin:    e.opts.Stdin,
		Stderr:   stderr,
	}

	// Best-effort: gather fresh [context] hook output for this invocation
	// (spec 021 FR-003) and expose allowed (non-destructive, non-private)
	// tasks to the agent over a localhost, token-gated MCP endpoint. The
	// same adapter serves both; its Tasks() already excludes the hook.
	var contextText string
	finish := func(error) {}
	if e.file != nil {
		if adapter := e.newAgentAdapter(); adapter != nil {
			// The [context] hook and the calls the agent makes run task
			// code for an agent: both are confined, under the mode of this
			// run's environment (spec 053). A mode that cannot be read stops
			// the task here, before its agent starts.
			if err := e.confineEndpoint(adapter); err != nil {
				return err
			}
			contextText = adapter.gatherContext(e.ctx, e.opts.Stderr)
			var stop func()
			stop, finish = e.openAgentEndpoint(task.Name, adapter, &opts)
			defer stop()
		}
	}

	finalText, err := agent.CLIProvider{}.Run(e.ctx, buildAgentPrompt(contextText, e.agentPrompt(lines)), opts)
	finish(err)
	if err != nil {
		return err
	}
	writeAgentText(stdout, finalText)
	return nil
}

// confineEndpoint gives the adapter of an agent task's endpoint its sandbox
// and tells the person when the tasks the agent calls are not confined. An
// (agent) task has no flag of its own, so the mode is the variable's.
func (e *engine) confineEndpoint(adapter *mcpAdapter) error {
	mode, err := sandboxModeOf(nil, e.opts.SandboxEnv)
	if err != nil {
		return err
	}
	state := e.endpointSandbox
	if state == nil {
		state = hostSandboxState(e.opts, mode, adapter.root, adapter.ident.runefile)
	}
	if state.enforcing() {
		_ = state.ready(e.ctx)
	}
	warnSandbox(e.opts.Stderr, e.theme, state)
	adapter.sandbox = state
	adapter.loaded, adapter.missing = e.loaded, e.missing
	return nil
}

// openAgentEndpoint starts the endpoint an agent task offers its agent and
// puts its address and token into opts. The run is recorded in the audit log
// first, as the parent of the calls the agent makes (spec 052): when it
// cannot be, no endpoint is opened, because a call nobody can record is not
// offered. It returns the function that stops the endpoint and the one that
// records how the agent ended. Both are safe to call when nothing started.
func (e *engine) openAgentEndpoint(task string, adapter *mcpAdapter, opts *agent.Options) (stop func(), finish func(error)) {
	stop, finish = func() {}, func(error) {}
	warning := e.theme.Warning.Render("warning")
	run, aud, err := e.startAgentRun(task, adapter)
	if err != nil {
		fmt.Fprintf(e.opts.Stderr, "%s: %s; the agent runs without task tools\n", warning, agentRunNotRecorded(err))
		return stop, finish
	}
	finish = func(runErr error) { run.finish(e.ctx, runErr, e.mask) }

	token := randomToken()
	serverOpts := e.agentMCPOptions(adapter.limit())
	serverOpts.Audit = aud
	addr, stopHTTP, err := mcpserver.New(adapter, serverOpts).StartHTTP(e.agentHTTPConfig(token))
	if err != nil {
		// Still best-effort, but say so: a silent skip leaves the user
		// wondering why the agent has no tool access.
		fmt.Fprintf(e.opts.Stderr, "%s: agent MCP endpoint unavailable; the agent runs without task tools: %v\n", warning, err)
		return stop, finish
	}
	opts.MCPURL = "http://" + addr
	opts.MCPToken = token
	return stopHTTP, finish
}

// agentRunNotRecorded words the reason an agent run could not be recorded.
// An error of the log already starts with "audit log:".
func agentRunNotRecorded(err error) string {
	return fmt.Sprintf("audit log: the agent run could not be recorded (%s)", strings.TrimPrefix(err.Error(), "audit log: "))
}

// agentHTTPConfig is the transport of the endpoint an agent task opens for
// its own agent: loopback, on a port the system picks. The transport's
// warning goes to stderr, so the endpoint could not leave loopback
// unannounced (spec 045 FR-013).
func (e *engine) agentHTTPConfig(token string) mcpserver.HTTPConfig {
	return mcpserver.HTTPConfig{
		Addr:  "127.0.0.1:0",
		Token: token,
		Warn:  warnTransport(e.opts.Stderr, e.theme),
	}
}

// agentMCPOptions is the authorization of the endpoint an agent task opens
// for its own agent. No AllowDestructive: that endpoint never permits
// destructive tasks, whatever flags started this run (spec 031 FR-015). No
// AllowDestructiveFlag either, so a refusal there does not suggest a restart
// that could never permit the task. No AllowList or DenyList: the serve
// filters do not reach it (spec 041 FR-017). outputLimit is the
// endpoint adapter's own limit, so the server never cuts a stream the adapter
// already cut at a different size (spec 042).
func (e *engine) agentMCPOptions(outputLimit int) mcpserver.Options {
	return mcpserver.Options{Version: e.opts.Version, OutputLimit: outputLimit}
}

// newAgentAdapter builds an MCP engine adapter from the engine's module state.
// It derives the same secret-value mask set as the `rune serve` path so a task
// the agent calls back into cannot leak a credential verbatim into the agent's
// chat history (the write-back surface the feature exists to protect). The
// run's own set also has what its tasks fetched (spec 067).
func (e *engine) newAgentAdapter() *mcpAdapter {
	set := e.secrets
	if set == nil {
		set = deriveMaskSet(e.env, e.tasks, e.settings.Secrets, e.settings.Unmasked)
	}
	return &mcpAdapter{
		file:      e.file,
		tasks:     e.tasks,
		assigns:   e.assigns,
		settings:  e.settings,
		root:      e.root,
		workDir:   e.workDir,
		baseEnv:   e.env,
		overrides: e.overrides,
		maskSet:   set,
		now:       e.now,
		goos:      e.goos,
		planIdent: e.planIdent,
		ident:     e.loadIdentity(),
		version:   e.opts.Version,
		clock:     e.clock,
		gitInfo:   e.gitInfo,
		stderr:    operatorStderr(e.opts.Stderr),
		receipts:  e.receiptSigner(),
	}
}

// agentPrompt is the body of an (agent) task without what this run fetched: a
// dependency can have left it in a file the body reads (spec 067 FR-007).
func (e *engine) agentPrompt(lines []shell.Line) string {
	return e.secrets.MaskAdded(joinBody(lines))
}

// buildAgentPrompt assembles the provider prompt: when the [context] hook
// produced text it is prepended under fixed delimiters (spec 021 FR-003);
// with no context text — no hook, an OS-skipped hook, or a hook that printed
// nothing — the body passes through unchanged, never a bare header (FR-009).
func buildAgentPrompt(contextText, body string) string {
	if contextText == "" {
		return body
	}
	return "## Project context (generated by Runefile [context] task)\n" +
		contextText + "\n\n## Task\n" + body
}

func randomToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// loadIdentity is the identity of the load this engine runs, for the audit
// record of an agent run. An engine built without one, as in a test, has
// none.
func (e *engine) loadIdentity() planIdentity {
	if e.identity != nil {
		return e.identity()
	}
	return e.planIdent
}
