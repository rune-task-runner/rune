package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/rune-task-runner/rune/internal/runtime/interp"
	"github.com/rune-task-runner/rune/internal/runtime/shell"
	"github.com/rune-task-runner/rune/mcpserver"
)

// The worker of a service (spec 064 R7) keeps its job pipe open as the
// server's control channel and writes events on its result pipe, one JSON
// line each, before the result of its body.

// serviceJob is what a job of a service adds: the readiness URL, and
// whether the worker shares a PID namespace with the body alone.
type serviceJob struct {
	Ready     string `json:"ready"`
	Namespace bool   `json:"namespace"`
}

// The messages on the control channel.
const (
	controlCheck = "check\n"
	controlStop  = "stop\n"
)

// The events of a service's worker.
const (
	eventInUse = "in-use"
	eventReady = "ready"
	eventCheck = "check"
)

// maxEventLine bounds one event line. The body runs in the worker and can
// reach its result pipe, so the server reads no more than this.
const maxEventLine = 1 << 10

// serviceEvent is one event: the address was in use, the service is ready
// after Ms milliseconds, or the answer to a check.
type serviceEvent struct {
	Event  string `json:"event"`
	Ms     int64  `json:"ms,omitempty"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
}

// runServiceJob is the worker's part of a service. It reports in-use and
// runs nothing when something answers at the address already. Otherwise it
// starts the body and checks the address every interval until a check
// passes while the body runs, then answers the server's checks until the
// body ends. A stop, or the end of the control channel, calls stop once.
// It returns once it wrote the body's result.
func runServiceJob(ctx context.Context, cfg checkConfig, job sandboxJob, control io.Reader, out io.Writer, stop func(), stdin io.Reader, stdout, stderr io.Writer) error {
	enc := json.NewEncoder(out)
	url := job.Service.Ready
	if addressInUse(ctx, cfg, url) {
		if err := writeEvent(out, serviceEvent{Event: eventInUse}); err != nil {
			return err
		}
		return enc.Encode(sandboxResult{})
	}

	start := time.Now()
	body := make(chan error, 1)
	// The body ends by a stop on the control channel, never by ctx: outside
	// the sandbox the SIGTERM stopBody sends to the group reaches this
	// process too and ends ctx, and the interpreter would then kill the body
	// before its grace period.
	go func() { body <- runJobBody(context.WithoutCancel(ctx), job, stdin, stdout, stderr) }()
	commands := make(chan string)
	quit := make(chan struct{})
	defer close(quit)
	go readControl(control, commands, quit)

	finish := func(err error) error {
		result := resultOf(err)
		result.Line, result.Message = clip(result.Line), clip(result.Message)
		return enc.Encode(result)
	}
	tick := time.NewTicker(cfg.interval)
	defer tick.Stop()
	ticks := tick.C
	stopped := false
	for {
		select {
		case err := <-body:
			return finish(err)
		case <-ticks:
			if !checkReady(ctx, cfg, url).Passed() {
				continue
			}
			// A check counts only while the body still runs: a process
			// the body left behind may answer after it ended.
			select {
			case err := <-body:
				return finish(err)
			default:
			}
			ticks = nil
			if err := writeEvent(out, serviceEvent{Event: eventReady, Ms: time.Since(start).Milliseconds()}); err != nil {
				return err
			}
		case cmd, ok := <-commands:
			if !ok {
				commands = nil
			}
			if !ok || cmd == controlStop {
				if !stopped {
					stopped = true
					stop()
				}
				continue
			}
			res := checkReady(ctx, cfg, url)
			if err := writeEvent(out, serviceEvent{Event: eventCheck, Status: res.Status, Error: res.Error}); err != nil {
				return err
			}
		}
	}
}

// writeEvent writes ev as one line of at most maxEventLine bytes. An error
// JSON escapes into more than that is cut until it fits: the server would
// take a longer line for a broken worker.
func writeEvent(out io.Writer, ev serviceEvent) error {
	for {
		line, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		if len(line) < maxEventLine || ev.Error == "" {
			_, err = out.Write(append(line, '\n'))
			return err
		}
		ev.Error = strings.ToValidUTF8(ev.Error[:len(ev.Error)/2], "")
	}
}

// runJobBody runs the body of a shell or interpreter job, as the worker of a
// call does.
func runJobBody(ctx context.Context, job sandboxJob, stdin io.Reader, stdout, stderr io.Writer) error {
	if job.Kind == jobInterp {
		return interp.Run(ctx, job.Task, job.Script, job.Command, job.Span, interp.Options{
			Stdin: stdin, Stdout: stdout, Stderr: stderr, Dir: job.Dir, Env: job.Env,
		})
	}
	return shell.Run(ctx, job.Task, job.Lines, shell.Options{
		Stdin: stdin, Stdout: stdout, Stderr: stderr, Dir: job.Dir, Env: job.Env, Quiet: job.Quiet,
	})
}

// readControl passes each message of the control channel on until quit is
// closed, and closes commands at the channel's end. A message it does not
// know ends the channel.
func readControl(control io.Reader, commands chan<- string, quit <-chan struct{}) {
	defer close(commands)
	r := bufio.NewReader(control)
	for {
		line, err := r.ReadString('\n')
		if line != controlCheck && line != controlStop {
			return
		}
		select {
		case commands <- line:
		case <-quit:
			return
		}
		if err != nil {
			return
		}
	}
}

// errEvent is an event line the server does not accept.
var errEvent = errors.New("an event the worker wrote could not be read")

// readServiceEvents reads what the worker of a service writes after its
// start mark: events, then exactly one result. It calls onEvent for each
// event as it arrives. A line it cannot read ends the read with errEvent:
// the worker is then taken to have ended without a result.
func readServiceEvents(r io.Reader, onEvent func(serviceEvent)) (sandboxResult, error) {
	br := bufio.NewReaderSize(r, maxWorkerResult)
	for {
		line, err := br.ReadSlice('\n')
		if err != nil {
			return sandboxResult{}, errEvent
		}
		if !bytes.HasPrefix(line, []byte(`{"event":`)) {
			var result sandboxResult
			if strictDecode(line, &result) != nil {
				return sandboxResult{}, errEvent
			}
			if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
				return sandboxResult{}, errEvent
			}
			return result, nil
		}
		var ev serviceEvent
		if len(line) > maxEventLine || strictDecode(line, &ev) != nil {
			return sandboxResult{}, errEvent
		}
		switch ev.Event {
		case eventInUse, eventReady, eventCheck:
			onEvent(ev)
		default:
			return sandboxResult{}, errEvent
		}
	}
}

// strictDecode decodes data, one JSON value that has no field v does not
// name and nothing after it.
func strictDecode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errEvent
	}
	return nil
}

// checkOf is the check an event answers.
func checkOf(ev serviceEvent) mcpserver.CheckResult {
	return mcpserver.CheckResult{Status: ev.Status, Error: ev.Error}
}
