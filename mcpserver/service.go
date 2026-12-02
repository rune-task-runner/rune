package mcpserver

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"
)

// A task with [service] runs until it is stopped. Over MCP it is four tools,
// T__start, T__status, T__logs and T__stop, and its instances belong to the
// session that started them (spec 064).

// ServiceInfo is what the engine says about a service task, on
// TaskInfo.Service.
type ServiceInfo struct {
	Ready   string        // the readiness URL, shown in results
	Timeout time.Duration // the startup deadline
}

// The bounds of services. ServiceLease is set by Options.ServiceLease; the
// others are fixed.
const (
	DefaultServiceLease = 30 * time.Minute
	// ServiceLogLimit is the size of each log buffer of an instance.
	ServiceLogLimit = 256 << 10
	// MaxServices is the number of live instances one server keeps.
	MaxServices = 16
	// DefaultLogLines and MaxLogLines bound the lines argument of a logs
	// tool.
	DefaultLogLines = 100
	MaxLogLines     = 1000
	// failedTailLines is how many of the last lines of each stream a failed
	// start returns.
	failedTailLines = 20
)

// The states of an instance. StateNone is reported for a session that has
// no instance of the task; it is never stored.
const (
	StateNone      = "none"
	StateStarting  = "starting"
	StateReady     = "ready"
	StateUnhealthy = "unhealthy"
	StateStopping  = "stopping"
	StateFailed    = "failed"
	StateExited    = "exited"
	StateStopped   = "stopped"
)

// The reasons a service stops.
const (
	StopRequested      = "requested"
	StopSessionEnded   = "session-ended"
	StopLeaseExpired   = "lease-expired"
	StopServerShutdown = "server-shutdown"
	StopReload         = "reload"
)

// The causes of a failed start.
const (
	CauseDeadline  = "deadline"
	CauseInUse     = "in-use"
	CauseExited    = "exited"
	CauseCancelled = "cancelled"
	CauseStopped   = "stopped"
	CauseWorker    = "worker"
)

// The events of a service an Auditor is told about.
const (
	ServiceEventReady   = "ready"
	ServiceEventFailed  = "failed"
	ServiceEventExited  = "exited"
	ServiceEventStopped = "stopped"
)

// ErrStopRequested is the cause of a start's context when a stop arrived
// while the instance was starting. The engine reports such a start with
// CauseStopped.
var ErrStopRequested = errors.New("stopped before it was ready")

// FormatServiceTimeout writes a startup deadline for a person: whole
// minutes from 2 minutes on (2m, 10m), whole seconds below that or between
// (60s, 90s), and Go's form otherwise.
func FormatServiceTimeout(d time.Duration) string {
	switch {
	case d >= 2*time.Minute && d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d%time.Second == 0:
		return strconv.Itoa(int(d/time.Second)) + "s"
	}
	return d.String()
}

// ServiceEngine is an optional Engine extension: an engine that implements
// it can start service tasks. A server whose engine does not refuses every
// start.
type ServiceEngine interface {
	// StartService binds the arguments, calls req.Admit, applies every
	// check a call gets, runs the task's dependencies, and launches the
	// service. It returns once the service is ready, with its process, or
	// with an error when it is not. When Admit returns an error,
	// StartService runs nothing and returns that error unchanged. A start
	// that launched and failed returns a *ServiceStartError after every
	// process of the service ended. ctx bounds the start, not the
	// service: a ready service keeps running when ctx ends.
	StartService(ctx context.Context, req ServiceRequest) (ServiceProcess, error)
}

// ServiceRequest is one start of a service.
type ServiceRequest struct {
	Task string
	// Instance is the id the instance gets when the server admits it.
	Instance string
	Args     map[string]string
	Lists    map[string][]string
	// Approve names the [confirm] tasks an approval would cover, and
	// Approver asks the person at the client, as for CallApproved. Both are
	// nil when no approval is needed.
	Approve  []string
	Approver func(context.Context, ApprovalRequest) error
	// Admit is the server's answer about the identity of the start, once
	// the arguments are bound and before anything runs.
	Admit func(ServiceIdentity) error
	// Stdout and Stderr are the instance's log buffers. The engine masks
	// what it writes to them.
	Stdout, Stderr io.Writer
}

// ServiceIdentity is what makes two starts of a task in one session the same
// service: the effective arguments, masked, defaults included, in
// declaration order, and the digest of the task's definition.
type ServiceIdentity struct {
	Args       []AuditArg
	Definition string
}

// Equal reports whether two identities are the same.
func (a ServiceIdentity) Equal(b ServiceIdentity) bool {
	return a.Definition == b.Definition && slices.EqualFunc(a.Args, b.Args, func(x, y AuditArg) bool {
		return x.Name == y.Name && x.Variadic == y.Variadic && slices.Equal(x.Values, y.Values)
	})
}

// ServiceProcess is a launched service. Every method is safe for concurrent
// use.
type ServiceProcess interface {
	// Check makes one readiness check now.
	Check(ctx context.Context) CheckResult
	// Done is closed when every process of the service has ended.
	Done() <-chan struct{}
	// Exit is the body's exit status once Done is closed, when there is
	// one.
	Exit() *int
	// Stop ends the service and every process it started, and returns when
	// they have ended, whatever asked for it. The error says what could not
	// be ended.
	Stop(reason string) error
}

// CheckResult is the answer to one readiness check: the HTTP status, or why
// there was none.
type CheckResult struct {
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Passed reports whether the check passed: an answer from 200 to 399.
func (c CheckResult) Passed() bool {
	return c.Error == "" && c.Status >= 200 && c.Status < 400
}

// ServiceStartError is a start that launched the service and failed. Every
// process of the service has ended when it is returned.
type ServiceStartError struct {
	Cause    string // one of the Cause constants
	ExitCode *int   // for CauseExited, when the body had a status
	Detail   string // the sentence for the agent, masked
}

func (e *ServiceStartError) Error() string { return e.Detail }

// ServiceAuditor is an optional Auditor extension: an Auditor that
// implements it is told what happens to each service.
type ServiceAuditor interface {
	ServiceEvent(ev AuditServiceEvent)
}

// AuditServiceEvent is one event of a service.
type AuditServiceEvent struct {
	Time     time.Time
	Event    string // one of the ServiceEvent constants
	Instance string
	Task     string
	Call     string // the id of the start call
	Session  string // the session id, as audit records give it
	Reason   string // the start cause or the stop reason; "" for ready
	ExitCode *int
	ReadyMs  int64 // for ready
}
