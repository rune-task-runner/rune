//go:build unix

package problems

import "syscall"

// openNonBlock opens a report file without waiting for a writer, so a named
// pipe put in its place cannot stall the call.
const openNonBlock = syscall.O_NONBLOCK
