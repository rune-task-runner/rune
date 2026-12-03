package cli

import (
	"testing"
	"time"
)

// waitGroupGone waits until no live process of the group pgid is left. A
// zombie is not live: in a container without an init nothing reaps the
// orphans of a killed group.
func waitGroupGone(t *testing.T, pgid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		left := groupMembers(pgid)
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("processes of group %d left: %v", pgid, left)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// groupMembers lists the live processes of group pgid.
func groupMembers(pgid int) []int {
	pids, _ := liveGroupMembers(pgid)
	return pids
}
