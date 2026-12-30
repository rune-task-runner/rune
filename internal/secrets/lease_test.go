package secrets

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func leaseJSON(seconds int, renewable bool) string {
	return fmt.Sprintf(`{"lease_id":"database/creds/app/L1","lease_duration":%d,"renewable":%v,"data":{"password":"s3cret"}}`, seconds, renewable)
}

const (
	readCall   = "vault read -format=json database/creds/app"
	renewCall  = "vault lease renew -format=json database/creds/app/L1"
	revokeCall = "vault lease revoke database/creds/app/L1"
)

func leased(t *testing.T) []Binding {
	return []Binding{bind(t, "P", "vault:database/creds/app#password")}
}

// FR-018: a lease lives as long as its task and no longer.
func TestLeaseIsRenewedAndRevoked(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: leaseJSON(60, true)} })
	b := leased(t)
	synctest.Test(t, func(t *testing.T) {
		creds, err := f.Fetch(t.Context(), b)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Second)
		creds.Release(t.Context())
		if want := []string{readCall, renewCall, renewCall, renewCall, revokeCall}; !slices.Equal(f.calls, want) {
			t.Errorf("calls %q, want %q", f.calls, want)
		}
		// Not twice, and nothing after the end.
		creds.Release(t.Context())
		time.Sleep(time.Hour)
		if len(f.calls) != 5 || len(f.warnings) != 0 {
			t.Errorf("calls %q, warnings %q", f.calls, f.warnings)
		}
	})
}

// Vault stops extending at the longest life of a lease: Rune stops asking,
// and says that the credential ended.
func TestLeaseThatIsNotExtended(t *testing.T) {
	start := time.Time{}
	f := newFake(t, func(call string) reply {
		if call == readCall {
			start = time.Now()
		}
		return reply{out: leaseJSON(int((60*time.Second - time.Since(start)).Seconds()), true)}
	})
	b := leased(t)
	synctest.Test(t, func(t *testing.T) {
		creds, err := f.Fetch(t.Context(), b)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		creds.Release(t.Context())
		// It is revoked too: only Vault knows whether it has ended.
		if want := []string{readCall, renewCall, revokeCall}; !slices.Equal(f.calls, want) {
			t.Errorf("calls %q, want %q", f.calls, want)
		}
		if len(f.warnings) != 1 || f.warnings[0] != "the credential of vault:database/creds/app expired while the task ran" {
			t.Errorf("warnings %q", f.warnings)
		}
	})
}

// A renewal that fails once is tried again; it is reported once.
func TestLeaseRenewalFails(t *testing.T) {
	failures := 1
	f := newFake(t, func(call string) reply {
		if call == renewCall && failures > 0 {
			failures--
			return reply{err: "connection refused s3cret", fail: true}
		}
		return reply{out: leaseJSON(60, true)}
	})
	b := leased(t)
	synctest.Test(t, func(t *testing.T) {
		creds, err := f.Fetch(t.Context(), b)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Second) // fails at 30, works at 45
		creds.Release(t.Context())
		if want := []string{readCall, renewCall, renewCall, revokeCall}; !slices.Equal(f.calls, want) {
			t.Errorf("calls %q, want %q", f.calls, want)
		}
		failures = 1000
		f.calls = nil
		if creds, err = f.Fetch(t.Context(), b); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		creds.Release(t.Context())
		if n := len(f.calls); n > 10 {
			t.Errorf("%d calls for one lease", n)
		}
	})
	want := []string{
		"could not renew the lease of vault:database/creds/app: vault failed (exit status -1)",
		"could not renew the lease of vault:database/creds/app: vault failed (exit status -1)",
		"the credential of vault:database/creds/app expired while the task ran",
	}
	if !slices.Equal(f.warnings, want) {
		t.Errorf("warnings %q", f.warnings)
	}
}

func TestLeaseRevocationFails(t *testing.T) {
	f := newFake(t, func(call string) reply {
		return reply{out: leaseJSON(3600, false), err: "s3cret", fail: call == revokeCall}
	})
	creds, err := f.Fetch(t.Context(), leased(t))
	if err != nil {
		t.Fatal(err)
	}
	creds.Release(t.Context())
	if len(f.warnings) != 1 || !strings.HasPrefix(f.warnings[0], "could not revoke the lease of vault:database/creds/app; it ends by itself: ") || strings.Contains(f.warnings[0], "s3cret") {
		t.Errorf("warnings %q", f.warnings)
	}
}

// The user's interrupt ends the task, and the lease is still given back.
func TestLeaseIsRevokedAfterCancellation(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: leaseJSON(3600, true)} })
	ctx, cancel := context.WithCancel(t.Context())
	creds, err := f.Fetch(ctx, leased(t))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	creds.Release(ctx)
	if want := []string{readCall, revokeCall}; !slices.Equal(f.calls, want) {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
}

// All or nothing: a second secret that fails gives back the first's lease.
func TestLeaseIsRevokedWhenAnotherSecretFails(t *testing.T) {
	f := newFake(t, func(call string) reply {
		if strings.HasPrefix(call, "op ") {
			return reply{fail: true}
		}
		return reply{out: leaseJSON(3600, true)}
	})
	if _, err := f.Fetch(t.Context(), append(leased(t), bind(t, "X", opRef))); err == nil || !strings.Contains(err.Error(), "secret X") {
		t.Errorf("error = %v", err)
	}
	if len(f.calls) != 3 || f.calls[2] != revokeCall || len(f.warnings) != 0 {
		t.Errorf("calls %q, warnings %q", f.calls, f.warnings)
	}
}

// FR-017: a short lease is fine when it can be renewed, and only then. One
// without a duration has no end.
func TestLeaseTooShort(t *testing.T) {
	out := leaseJSON(30, false)
	f := newFake(t, func(string) reply { return reply{out: out} })
	if _, err := f.Fetch(t.Context(), leased(t)); err == nil || !strings.Contains(err.Error(), "ends within a minute") {
		t.Errorf("error = %v", err)
	}
	if f.calls[len(f.calls)-1] != revokeCall || len(f.warnings) != 0 {
		t.Errorf("calls %q, warnings %q", f.calls, f.warnings)
	}
	for _, out = range []string{leaseJSON(30, true), leaseJSON(0, true)} {
		creds, err := f.Fetch(t.Context(), leased(t))
		if err != nil {
			t.Errorf("%s: %v", out, err)
		}
		creds.Release(t.Context())
	}
}

// A read that ends well as the run is cancelled took a lease all the same.
func TestLeaseIsRevokedWhenCancelledDuringTheRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := newFake(t, func(call string) reply {
		if call == readCall {
			cancel()
		}
		return reply{out: leaseJSON(3600, true)}
	})
	if _, err := f.Fetch(ctx, leased(t)); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if want := []string{readCall, revokeCall}; !slices.Equal(f.calls, want) {
		t.Errorf("calls %q, want %q", f.calls, want)
	}
}

// Two leases whose revocations do not answer take as long as one, so that a
// server that stops gets to both.
func TestLeasesAreRevokedAtOnce(t *testing.T) {
	f := newFake(t, func(string) reply { return reply{out: leaseJSON(3600, false)} })
	b := append(leased(t), bind(t, "Q", "vault:database/creds/other#password"))
	synctest.Test(t, func(t *testing.T) {
		creds, err := f.Fetch(t.Context(), b)
		if err != nil {
			t.Fatal(err)
		}
		var revoked, warned atomic.Int32
		f.Run = func(ctx context.Context, _ *exec.Cmd) error {
			revoked.Add(1)
			<-ctx.Done()
			return ctx.Err()
		}
		f.Warn = func(string, ...any) { warned.Add(1) }
		start := time.Now()
		creds.Release(t.Context())
		if took := time.Since(start); took != leaseTimeout || revoked.Load() != 2 || warned.Load() != 2 {
			t.Errorf("took %s, %d revocations, %d warnings", took, revoked.Load(), warned.Load())
		}
	})
}

// A renewal whose answer was lost can have extended the lease: it is revoked
// although it looks expired.
func TestLeaseIsRevokedAfterItsEstimatedEnd(t *testing.T) {
	f := newFake(t, func(call string) reply {
		if call == renewCall {
			return reply{out: "cut off"}
		}
		return reply{out: leaseJSON(60, true)}
	})
	b := leased(t)
	synctest.Test(t, func(t *testing.T) {
		creds, err := f.Fetch(t.Context(), b)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Minute)
		creds.Release(t.Context())
	})
	if f.calls[len(f.calls)-1] != revokeCall {
		t.Errorf("calls %q", f.calls)
	}
	if n := len(f.warnings); n != 2 || !strings.Contains(f.warnings[1], "expired while the task ran") {
		t.Errorf("warnings %q", f.warnings)
	}
}

// FR-017, FR-018: a lease is renewed, and its end looked at again, while the
// other secrets are read.
func TestLeaseDuringALaterRead(t *testing.T) {
	const refused = "secret P (vault:database/creds/app#password): the credential has expired or ends within a minute"
	for _, c := range []struct {
		name      string
		seconds   int
		renewable bool
		failing   bool
		want      string
	}{
		{"renewed", 10, true, false, ""},
		{"not renewable", 70, false, false, refused},
		{"renewal fails", 10, true, true, refused},
	} {
		t.Run(c.name, func(t *testing.T) {
			var renewals atomic.Int32
			var revoked atomic.Bool
			f := newFake(t, nil)
			f.Run = func(_ context.Context, cmd *exec.Cmd) error {
				switch call := strings.Join(cmd.Args[1:], " "); {
				case strings.HasPrefix(call, "lease renew"):
					renewals.Add(1)
					if c.failing {
						return &exec.ExitError{}
					}
				case strings.HasPrefix(call, "lease revoke"):
					revoked.Store(true)
				case strings.HasPrefix(call, "read --no-newline"):
					time.Sleep(15 * time.Second)
					_, _ = cmd.Stdout.Write([]byte("op-value"))
					return nil
				}
				_, _ = cmd.Stdout.Write([]byte(leaseJSON(c.seconds, c.renewable)))
				return nil
			}
			f.Warn = nil
			b := append(leased(t), bind(t, "X", opRef))
			synctest.Test(t, func(t *testing.T) {
				creds, err := f.Fetch(t.Context(), b)
				if (err == nil) != (c.want == "") || (err != nil && err.Error() != c.want) {
					t.Errorf("error = %v, want %q", err, c.want)
				}
				if (renewals.Load() > 0) != c.renewable || revoked.Load() != (err != nil) {
					t.Errorf("%d renewals, revoked %v", renewals.Load(), revoked.Load())
				}
				creds.Release(t.Context())
			})
		})
	}
}
