package mcpserver

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestCallsEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c calls
		released := false
		ctx, done, err := c.start(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			defer done()
			<-ctx.Done()
			time.Sleep(2 * time.Second) // gives back what it holds
			released = true
		}()
		// One that is over is neither cancelled nor waited for.
		_, over, err := c.start(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		over()
		c.end(callEndLimit)
		if !released {
			t.Error("end did not wait for the call")
		}
		if _, _, err := c.start(t.Context()); !errors.Is(err, errServerStopped) {
			t.Errorf("a call after the end: %v", err)
		}
	})
}

// A call that cannot be cancelled does not keep the server.
func TestCallsEndIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c calls
		_, done, err := c.start(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		c.end(callEndLimit)
		if took := time.Since(start); took != callEndLimit {
			t.Errorf("end took %s", took)
		}
		done()
	})
}
