package b

import "testing"

func TestShout(t *testing.T) {
	if Shout() != "hello!" {
		t.Fatal(Shout())
	}
}
