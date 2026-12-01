package crash

import "testing"

func TestPanic(t *testing.T) {
	Set(nil, "x", 1)
}
