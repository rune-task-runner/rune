//go:build runetest

package main

import (
	"context"
	"os"

	"github.com/sigstore/sigstore-go/pkg/sign"

	"github.com/rune-task-runner/rune/internal/receipt"
	"github.com/rune-task-runner/rune/internal/receipt/sigstoretest"
)

// sigstoreSource lets integration tests (which build the binary with
// `-tags runetest`) sign and check keyless receipts with a private Sigstore:
//
//	RUNE_TEST_SIGSTORE  a file sigstoretest.Authority.Save wrote
//
// The file is read when Sigstore is first needed, so a command that never
// needs it is not affected by a missing one. This file is NOT compiled into
// production binaries, so a released `rune` honors no such variable.
func sigstoreSource() func(context.Context, bool) (*receipt.Sigstore, error) {
	path := os.Getenv("RUNE_TEST_SIGSTORE")
	if path == "" {
		return nil
	}
	return func(context.Context, bool) (*receipt.Sigstore, error) {
		a, err := sigstoretest.Load(path)
		if err != nil {
			return nil, err
		}
		trust, err := a.TrustedRoot()
		if err != nil {
			return nil, err
		}
		return &receipt.Sigstore{Trust: trust, CA: a.CA(), Logs: []sign.Transparency{a.Log()}}, nil
	}
}
