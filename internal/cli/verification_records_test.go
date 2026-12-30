package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/cache"
	"github.com/rune-task-runner/rune/internal/receipt"
)

// Spec 066 US3: no success is recorded before the check passed. The body
// counts its runs in ran.log; the check passes when the file ok is there.
const checkedCache = "set receipts\n\n[cache(inputs=[\"in.txt\"])]\n[verify(\"echo x >> checked.log; test -f ok.log\")]\nbuild:\n    @echo x >> ran.log\n"

func countLines(t *testing.T, dir, name string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

func setOK(t *testing.T, dir string, ok bool) {
	t.Helper()
	path := filepath.Join(dir, "ok.log")
	if !ok {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// newest returns the receipt that was not in seen, and adds it.
func newest(t *testing.T, dir string, seen map[string]bool) receipt.Receipt {
	t.Helper()
	var found []receipt.Receipt
	for _, rc := range readReceipts(t, dir) {
		if !seen[rc.ID] {
			found = append(found, rc)
			seen[rc.ID] = true
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d new receipts, want 1", len(found))
	}
	return found[0]
}

func TestVerifyAndCache(t *testing.T) {
	dir := receiptProject(t, checkedCache, map[string]string{".gitignore": "*.log\n", "in.txt": "a\n"}, true)
	seen := map[string]bool{}
	steps := []struct {
		name          string
		before        func()
		code          int
		bodies        int
		status        string
		check         string
		exit, checked int
	}{
		{"a failed check stores nothing", func() {}, 1, 1, receipt.StatusFailed, "failed", 1, 1},
		{"so the body runs again", func() { setOK(t, dir, true) }, 0, 2, receipt.StatusPassed, "passed", 0, 2},
		{"a cached body is checked", func() {}, 0, 2, receipt.StatusCached, "passed", 0, 3},
		{"a cached body whose check fails", func() { setOK(t, dir, false) }, 1, 2, receipt.StatusFailed, "failed", 1, 4},
		{"has no record any more", func() { setOK(t, dir, true) }, 0, 3, receipt.StatusPassed, "passed", 0, 5},
	}
	for _, s := range steps {
		s.before()
		_, err := runReceipts(t, dir, Options{}, "build")
		if code := CodeFor(err); (err == nil) != (s.code == 0) || err != nil && code != s.code {
			t.Errorf("%s: err %v", s.name, err)
		}
		if got := countLines(t, dir, "ran.log"); got != s.bodies {
			t.Errorf("%s: the body ran %d times, want %d", s.name, got, s.bodies)
		}
		if got := countLines(t, dir, "checked.log"); got != s.checked {
			t.Errorf("%s: the check ran %d times, want %d", s.name, got, s.checked)
		}
		rc := newest(t, dir, seen)
		if rc.Status != s.status || rc.Verification == nil || rc.Verification.Outcome != s.check || rc.Verification.ExitCode == nil || *rc.Verification.ExitCode != s.exit {
			t.Errorf("%s: status %s, verification %+v", s.name, rc.Status, rc.Verification)
		}
	}
}

// A failed check removes the record of an earlier success: A, then B whose
// check fails, then A again is a miss, since B's body changed the target.
func TestVerifyForgetsTheEarlierRecord(t *testing.T) {
	src := "[cache(inputs=[\"in.txt\"])]\n[verify(\"grep -q A in.txt\")]\nbuild:\n    @echo x >> ran.log\n"
	src = strings.Replace(src, "grep -q A in.txt", "read v < in.txt; test $v = A", 1)
	dir := receiptProject(t, src, map[string]string{"in.txt": "A\n"}, false)
	for i, in := range []string{"A\n", "B\n", "A\n"} {
		if err := os.WriteFile(filepath.Join(dir, "in.txt"), []byte(in), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := runReceipts(t, dir, Options{}, "build")
		if (err != nil) != (in == "B\n") {
			t.Errorf("run %d: %v", i, err)
		}
	}
	if got := countLines(t, dir, "ran.log"); got != 3 {
		t.Errorf("the body ran %d times, want 3", got)
	}
}

// The same holds when the body ran as a failure hook, which reads and writes
// no record itself.
func TestVerifyOfAFailHookForgetsTheRecord(t *testing.T) {
	src := "main: || rollback\n    @exit 5\n\n[cache(inputs=[\"in.txt\"])]\n[verify(\"test -f ok.log\")]\nrollback:\n    @echo x >> ran.log\n"
	dir := receiptProject(t, src, map[string]string{"in.txt": "a\n"}, false)
	setOK(t, dir, true)
	if _, err := runReceipts(t, dir, Options{}, "rollback"); err != nil {
		t.Fatal(err)
	}
	setOK(t, dir, false)
	if _, err := runReceipts(t, dir, Options{}, "main"); CodeFor(err) != 5 {
		t.Fatalf("main: %v", err)
	}
	setOK(t, dir, true)
	if _, err := runReceipts(t, dir, Options{}, "rollback"); err != nil {
		t.Fatal(err)
	}
	if got := countLines(t, dir, "ran.log"); got != 3 {
		t.Errorf("the body ran %d times, want 3", got)
	}
}

func TestForgetCachedWarns(t *testing.T) {
	eng, _, errb := confirmEngine(t, "t:\n    @echo x\n", nil, false, false)
	spec := cache.Spec{Key: "t", Root: t.TempDir()}
	eng.forgetCached(eng.tasks["t"], spec)
	if errb.Len() != 0 {
		t.Errorf("without a record: %q", errb.String())
	}
	if err := os.MkdirAll(filepath.Join(cache.RecordPath(spec), "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	eng.forgetCached(eng.tasks["t"], spec)
	if !strings.Contains(errb.String(), "failed to remove the cache record of t: ") {
		t.Errorf("stderr = %q", errb.String())
	}
}

// A body that failed, or a check that did not end, has no verification in
// its receipt.
func TestVerifyReceiptWithoutACheck(t *testing.T) {
	src := "set receipts\n\n[verify(\"true\")]\nbad:\n    @exit 5\n\nplain:\n    @echo x\n"
	dir := receiptProject(t, src, map[string]string{}, true)
	_, _ = runReceipts(t, dir, Options{}, "bad")
	_, _ = runReceipts(t, dir, Options{}, "plain")
	for _, rc := range readReceipts(t, dir) {
		if rc.Verification != nil {
			t.Errorf("%s: %+v", rc.Task, rc.Verification)
		}
	}
}

func TestVerifyTimeoutReceipt(t *testing.T) {
	src := "set receipts\n\n[verify(\"while true; do :; done\", timeout=\"1s\")]\nt:\n    @echo x\n"
	dir := receiptProject(t, src, map[string]string{}, true)
	_, _ = runReceipts(t, dir, Options{}, "t")
	rc := readReceipts(t, dir)[0]
	if rc.Status != receipt.StatusFailed || rc.ExitCode == nil || *rc.ExitCode != 1 || rc.Verification == nil || rc.Verification.Outcome != "timed-out" || rc.Verification.ExitCode != nil {
		t.Errorf("receipt = %+v, verification %+v", rc, rc.Verification)
	}
}

// A reused body is checked, and only a receipt whose check passed is reused.
func TestVerifyAndReuse(t *testing.T) {
	src := "set receipts\n\n[reuse]\n[verify(\"echo x >> checked.log; test -f ok.log\")]\ncheck:\n    @echo x >> ran.log\n"
	dir := reuseProject(t, src)
	seen := map[string]bool{}
	_, err := runReceipts(t, dir, Options{}, "check")
	if CodeFor(err) != 1 {
		t.Fatal(err)
	}
	keyFile := publicKeyFile(t, localPublicKey(t))
	newest(t, dir, seen)
	setOK(t, dir, true)
	if _, err := runReceipts(t, dir, Options{ReuseKeys: []string{keyFile}}, "check"); err != nil || runs(t, dir) != 2 {
		t.Fatalf("the receipt of a failed check was reused: %v, runs %d", err, runs(t, dir))
	}
	passed := newest(t, dir, seen)
	for _, ok := range []bool{true, false} {
		if !ok {
			setOK(t, dir, false)
		}
		stderr, err := runReceipts(t, dir, Options{ReuseKeys: []string{keyFile}}, "check")
		if (err == nil) != ok || runs(t, dir) != 2 || !strings.Contains(stderr, "reused: check (") || !strings.Contains(stderr, "verifying: check\n") {
			t.Errorf("ok %v: %v, runs %d, stderr %q", ok, err, runs(t, dir), stderr)
		}
		rc := newest(t, dir, seen)
		want := receipt.StatusCached
		if !ok {
			want = receipt.StatusFailed
		}
		if rc.Status != want || rc.Related == nil || rc.Related.Reuses != passed.ID {
			t.Errorf("ok %v: receipt %+v", ok, rc)
		}
	}
	if got := countLines(t, dir, "checked.log"); got != 4 {
		t.Errorf("the check ran %d times, want 4", got)
	}
}
