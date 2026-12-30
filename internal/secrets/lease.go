package secrets

import (
	"context"
	"errors"
	"sync"
	"time"
)

// lease is a credential that ends. Only Vault's have an id and can be
// renewed and revoked.
type lease struct {
	ref Ref
	id  string

	mu        sync.Mutex // the renewal changes what follows
	expires   time.Time  // zero when Vault gave no duration
	renewable bool
}

// left is how long l lasts and whether it can be renewed. ends is false for
// one without an end.
func (l *lease) left() (left time.Duration, renewable, ends bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Until(l.expires), l.renewable, !l.expires.IsZero()
}

// check refuses a credential that a body could not use for long. A nil lease
// is a secret that has no end.
func (l *lease) check() error {
	if l == nil {
		return nil
	}
	if left, renewable, ends := l.left(); ends && (left <= 0 || (!renewable && left < minLeft)) {
		return errors.New("the credential has expired or ends within a minute")
	}
	return nil
}

// extend takes over the duration of an answer Vault gave at now.
func (l *lease) extend(v vaultAnswer, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	before := l.expires
	l.expires, l.renewable = time.Time{}, false
	if v.LeaseDuration <= 0 {
		return
	}
	l.expires = now.Add(time.Duration(v.LeaseDuration) * time.Second)
	// Vault stops extending a lease at its longest life, and says so only
	// with the shorter duration.
	l.renewable = v.Renewable && (before.IsZero() || l.expires.Sub(before) >= time.Second)
}

// keeper returns the function that has a lease renewed from now until
// Release, also while other secrets are still being read.
func (c *Credentials) keeper(ctx context.Context) func(*lease) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	c.stop = func() {
		cancel()
		wg.Wait()
	}
	return func(l *lease) { wg.Go(func() { c.f.renew(ctx, l) }) }
}

// renew extends l each time half of what is left of it has passed. A renewal
// that failed is tried again the same way, until too little is left.
func (f *Fetcher) renew(ctx context.Context, l *lease) {
	warned := false
	for {
		left, renewable, _ := l.left()
		if !renewable || left < time.Second {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(left / 2):
		}
		out, err := f.run(ctx, leaseTimeout, l.ref, "lease", "renew", "-format=json", l.id)
		if ctx.Err() != nil {
			return
		}
		var v vaultAnswer
		if err == nil {
			v, err = decodeVault(out)
		}
		if err != nil {
			if !warned {
				f.warnf("could not renew the lease of %s: %v", l.ref, err)
			}
			warned = true
			continue
		}
		l.extend(v, time.Now())
	}
}

// Release ends the credentials: nothing renews them any more, and their
// leases are revoked, also when ctx has ended. It may be called on nil and
// more than once.
func (c *Credentials) Release(ctx context.Context) {
	if c == nil {
		return
	}
	if c.stop != nil {
		c.stop()
	}
	// At once: a server that stops waits only as long as one of them takes.
	var wg sync.WaitGroup
	for _, l := range c.leases {
		// Not for a credential that was refused because it had expired.
		if left, _, ends := l.left(); c.used && ends && left <= 0 {
			c.f.warnf("the credential of %s expired while the task ran", l.ref)
		}
		// Revoked all the same: Vault can have extended the lease in a
		// renewal whose answer did not arrive.
		if l.id == "" {
			continue
		}
		wg.Go(func() {
			if _, err := c.f.run(context.WithoutCancel(ctx), leaseTimeout, l.ref, "lease", "revoke", l.id); err != nil {
				c.f.warnf("could not revoke the lease of %s; it ends by itself: %v", l.ref, err)
			}
		})
	}
	wg.Wait()
	*c = Credentials{}
}

func (f *Fetcher) warnf(format string, args ...any) {
	if f.Warn != nil {
		f.Warn(format, args...)
	}
}
