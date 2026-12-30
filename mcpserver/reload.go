package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// snapshot is one load of an engine: what calls run against until the next
// Replace. It is never changed after it is stored.
type snapshot struct {
	engine Engine
	// tasks holds the exposed tasks by tool name, and services the tools of
	// the exposed service tasks (spec 064). A call to a name in neither is
	// a call to an unknown tool.
	tasks    map[string]TaskInfo
	services map[string]serviceTool
	// affected holds the tasks of the T__affected tools, by tool name.
	affected map[string]TaskInfo
	// exposed counts the tasks registered as tools, exposable the tasks the
	// engine offered.
	exposed, exposable int
	outputLimit        int // brought into range
}

// Change counts what a Replace did to the tool list.
type Change struct{ Added, Removed, Changed int }

// Replace makes engine the server's engine and its tasks the server's tools,
// under the Options given to New. outputLimit is as Options.OutputLimit.
// Calls in progress finish on the engine they started with. Connected clients
// are notified when the tool list differs. Safe for concurrent use.
func (s *Server) Replace(engine Engine, outputLimit int) Change {
	next := &snapshot{
		engine:      engine,
		tasks:       map[string]TaskInfo{},
		services:    map[string]serviceTool{},
		affected:    map[string]TaskInfo{},
		outputLimit: clampLimit(outputLimit),
	}
	_, selects := engine.(AffectedEngine)
	tools := map[string]*mcp.Tool{}
	var services []TaskInfo
	for _, t := range engine.Tasks() {
		next.exposable++
		// A hidden task is never registered, so the SDK answers a call to it
		// exactly as it answers a name no task has (spec 041 FR-004).
		if !s.exposes(t.Name) {
			continue
		}
		next.exposed++
		if t.Service != nil {
			services = append(services, t)
			continue
		}
		tool := toolFor(t)
		tools[tool.Name] = tool
		next.tasks[tool.Name] = t
		if t.Affected && selects {
			at := affectedTool(t)
			next.affected[at.Name] = t
		}
	}
	// A task's tool keeps its name: the analyzer refuses a Runefile where
	// an affected tool takes another task's, so this only guards.
	for name, t := range next.affected {
		if _, taken := tools[name]; taken {
			delete(next.affected, name)
			continue
		}
		tools[name] = affectedTool(t)
	}
	// A service task is its four tools. A task's tool keeps its name: a
	// Runefile the analyzer accepted has no such clash.
	for _, t := range services {
		for name, tool := range serviceToolsFor(t) {
			if _, taken := tools[name]; taken {
				continue
			}
			tools[name] = tool
			next.services[name] = serviceTool{task: t, kind: strings.TrimPrefix(name, toolName(t.Name)+"__")}
		}
	}

	s.swapMu.Lock()
	defer s.swapMu.Unlock()
	s.state.Store(next)
	// After the store: a start admitted from now on sees the new tools.
	s.services.remove(func(task string) bool {
		return slices.ContainsFunc(services, func(t TaskInfo) bool { return t.Name == task })
	})

	var change Change
	var removed []string
	for name := range s.registered {
		if _, ok := tools[name]; !ok {
			removed = append(removed, name)
			delete(s.registered, name)
		}
	}
	change.Removed = len(removed)
	if len(removed) > 0 {
		s.mcp.RemoveTools(removed...)
	}
	for name, tool := range tools {
		// The JSON is what a client sees, so equal bytes mean the client has
		// nothing to learn. AddTool always notifies; skipping it here is what
		// keeps a body-only edit silent (spec 043 FR-017).
		advertised, err := json.Marshal(tool)
		if err != nil {
			// toolFor builds from strings, booleans, and maps of them.
			panic("mcpserver: tool " + name + " does not marshal: " + err.Error())
		}
		old, known := s.registered[name]
		if known && bytes.Equal(old, advertised) {
			continue
		}
		if known {
			change.Changed++
		} else {
			change.Added++
		}
		s.registered[name] = advertised
		if _, ok := next.services[name]; ok {
			s.mcp.AddTool(tool, s.serviceHandler(name))
			continue
		}
		if _, ok := next.affected[name]; ok {
			s.mcp.AddTool(tool, s.affectedHandler(name))
			continue
		}
		s.mcp.AddTool(tool, s.handler(name))
	}
	return change
}

// SetInstructions sets the instructions that sessions started from now on
// receive. It must already be masked, as Options.Instructions.
func (s *Server) SetInstructions(text string) {
	s.instructions.Store(&text)
}

// middleware gives two requests the server's current state: tools/list waits
// out a Replace, so it never returns part of one, and initialize carries the
// instructions in force now. The SDK reads its own instructions once, when
// the server is built.
//
// With an Auditor it also reports every request, around that work, so the
// record of a tool call starts before the SDK looks the tool up (spec 052).
func (s *Server) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	served := s.serve(next)
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == "tools/call" && !s.isServiceTool(req) {
			// Around the audit too, so that a stopped server's record is whole.
			callCtx, done, err := s.calls.start(ctx)
			if err != nil {
				return nil, err
			}
			defer done()
			ctx = callCtx
		}
		switch {
		case s.opts.Audit == nil:
			return served(ctx, method, req)
		case method == "tools/call":
			return s.auditCall(ctx, method, req, served)
		}
		return s.auditRequest(ctx, method, req, served)
	}
}

func (s *Server) isServiceTool(req mcp.Request) bool {
	name, _ := callParams(req)
	_, ok := s.state.Load().services[name]
	return ok
}

func (s *Server) serve(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		// Every request renews the lease of its session's services, when it
		// arrives and when it is answered, and holds it while it runs: a call
		// that takes longer than the lease leaves the session active.
		if ss, ok := req.GetSession().(*mcp.ServerSession); ok {
			s.services.requestStarted(ss)
			defer s.services.requestEnded(ss)
		}
		switch method {
		case "tools/list":
			s.swapMu.RLock()
			defer s.swapMu.RUnlock()
		case "initialize":
			res, err := next(ctx, method, req)
			if init, ok := res.(*mcp.InitializeResult); ok && err == nil {
				init.Instructions = *s.instructions.Load()
			}
			return res, err
		}
		return next(ctx, method, req)
	}
}
