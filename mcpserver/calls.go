package mcpserver

import (
	"context"
	"errors"
	"sync"
	"time"
)

// callEndLimit is how long a stopped server waits for its calls. It is longer
// than the engine takes to end a task (6 s) and give its credentials back
// (10 s).
const callEndLimit = 20 * time.Second

var errServerStopped = errors.New("the server is shutting down")

// calls are the calls of tasks in progress. A stopped server cancels them and
// waits for them before the process ends: a task gives its credentials back
// when it ends (spec 067). The tools of a service are not among them; the
// registry of services ends a start itself.
type calls struct {
	mu      sync.Mutex
	ended   bool
	cancels map[*context.CancelFunc]struct{}
	work    sync.WaitGroup
}

// start counts a call until done is called. Its context ends with ctx or with
// end, after which no call starts.
func (c *calls) start(ctx context.Context) (callCtx context.Context, done func(), err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return nil, nil, errServerStopped
	}
	callCtx, cancel := context.WithCancel(ctx)
	if c.cancels == nil {
		c.cancels = map[*context.CancelFunc]struct{}{}
	}
	c.cancels[&cancel] = struct{}{}
	c.work.Add(1)
	return callCtx, func() {
		c.mu.Lock()
		delete(c.cancels, &cancel)
		c.mu.Unlock()
		cancel()
		c.work.Done()
	}, nil
}

// end cancels every call and waits until they have returned, for limit at
// most.
func (c *calls) end(limit time.Duration) {
	c.mu.Lock()
	c.ended = true
	for cancel := range c.cancels {
		(*cancel)()
	}
	c.mu.Unlock()
	returned := make(chan struct{})
	go func() {
		c.work.Wait()
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(limit):
	}
}
