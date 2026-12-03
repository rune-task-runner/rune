//go:build !linux

package cli

import "testing"

// assertTreeGone has no process table to read on this system; the job
// object tests check the tree on Windows.
func assertTreeGone(*testing.T, *workerProcess) {}
