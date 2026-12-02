package cli

import "testing"

// assertTreeGone checks that no process of a service outside the sandbox is
// left.
func assertTreeGone(t *testing.T, p *workerProcess) {
	t.Helper()
	if p.tree != nil {
		waitGroupGone(t, p.tree.pgid)
	}
}
