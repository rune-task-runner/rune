package secrets

import (
	"context"
	"sync"
	"time"
)

// lease is a credential that ends. Only Vault's have an id and can be
// renewed and revoked.
type lease struct {
	ref       Ref
	id        string
	expires   time.Time // zero when Vault gave no duration
	renewable bool
}

func (l *lease) ends() bool { return !l.expires.IsZero() }

// extend takes over the duration of an answer Vault gave at now.
func (l *lease) extend(v vaultAnswer, now time.Time) {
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

// keep renews the leases until Release.
func (c *Credentials) keep(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, l := range c.leases {
		if l.renewable {
			wg.Go(func() { c.f.renew(ctx, l) })
		}
	}
	c.stop = func() {
		cancel()
		wg.Wait()
	}
}

// renew extends l each time half of what is left of it has passed. A renewal
// that failed is tried again the same way, until too little is left.
func (f *Fetcher) renew(ctx context.Context, l *lease) {
	warned := false
	for l.renewable {
		left := time.Until(l.expires)
		if left < time.Second {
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
		// Without this the warning would come for a credential that was
		// refused because it had expired.
		if c.stop != nil && l.ends() && !time.Now().Before(l.expires) {
			c.f.warnf("the credential of %s expired while the task ran", l.ref)
			continue
		}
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
