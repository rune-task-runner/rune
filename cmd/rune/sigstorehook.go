//go:build !runetest

package main

import (
	"context"

	"github.com/rune-task-runner/rune/internal/receipt"
)

// sigstoreSource is nil in a released binary: keyless receipts are signed
// with and checked against the public Sigstore instance only (spec 062).
// sigstorehook_runetest.go lets tests use a private one.
func sigstoreSource() func(context.Context, bool) (*receipt.Sigstore, error) { return nil }
