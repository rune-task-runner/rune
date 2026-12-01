package parse

import "testing"

func TestWords(t *testing.T) {
	if got := Words("a b"); got != 2 {
		t.Errorf("Words(%q) = %d, want 2", "a b", got)
	}
}

func TestTable(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want int
	}{{"empty", "", 0}, {"one", "a", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Words(tc.in); got != tc.want {
				t.Errorf("Words(%q) = %d, want %d\nsecond line of the message", tc.in, got, tc.want)
			}
		})
	}
}

func TestFailNoMessage(t *testing.T) {
	t.Fail()
}

func TestLogThenPass(t *testing.T) {
	t.Log("only a log line")
}
