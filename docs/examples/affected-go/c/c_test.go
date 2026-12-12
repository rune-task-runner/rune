package c

import (
	"testing"

	"example.com/affected/b"
)

func TestName(t *testing.T) {
	if Name()+b.Shout() != "chello!" {
		t.Fatal(Name())
	}
}
