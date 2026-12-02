//go:build unix && !linux

package cli

import "syscall"

// dieWithServer has no way to tie the worker to the server on this system:
// a service outside the sandbox outlives a server that is killed (spec 064
// R9), and the next server warns about it.
func dieWithServer(*syscall.SysProcAttr) {}

// treeExists reports whether any process of the group the worker pid led
// is left.
func treeExists(pid int) bool { return processExists(-pid) }
