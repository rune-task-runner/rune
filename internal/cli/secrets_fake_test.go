package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeProviderVar names the directory a stand-in for a provider's program
// answers from. The stand-in is the test binary under the program's name, so
// it runs on every platform.
const fakeProviderVar = "RUNE_TEST_FAKE_PROVIDER"

var fakePrograms = []string{"aws", "vault", "op", "gcloud"}

func fakeName(arg0 string) string { return strings.TrimSuffix(filepath.Base(arg0), ".exe") }

func isFakeProvider(arg0 string) bool { return slices.Contains(fakePrograms, fakeName(arg0)) }

// runFakeProvider logs the call, then prints the file NAME.out, or fails with
// NAME.err, or NAME-ARG.err for its first argument. "%" in the answer becomes the number of the process, so that two
// calls can be told apart.
func runFakeProvider(dir string, args []string) int {
	name := fakeName(args[0])
	log, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 9
	}
	fmt.Fprintln(log, strings.Join(append([]string{name}, args[1:]...), " "))
	_ = log.Close()
	for _, file := range []string{name + ".err", name + "-" + args[1] + ".err"} {
		if text, err := os.ReadFile(filepath.Join(dir, file)); err == nil {
			_, _ = os.Stderr.Write(text)
			return 2
		}
	}
	text, err := os.ReadFile(filepath.Join(dir, name+".out"))
	if err != nil {
		return 9
	}
	fmt.Print(strings.ReplaceAll(string(text), "%", strconv.Itoa(os.Getpid())))
	return 0
}

// fakeBin is a directory with a stand-in for every program, made once.
var fakeBin = sync.OnceValues(func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// Under the state directory, which TestMain removes.
	dir, err := os.MkdirTemp(os.Getenv("XDG_STATE_HOME"), "providers")
	if err != nil {
		return "", err
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	first := filepath.Join(dir, fakePrograms[0]+ext)
	if err := copyProgram(exe, first); err != nil {
		return "", err
	}
	for _, name := range fakePrograms[1:] {
		if os.Link(first, filepath.Join(dir, name+ext)) == nil {
			continue
		}
		if err := copyProgram(exe, filepath.Join(dir, name+ext)); err != nil {
			return "", err
		}
	}
	return dir, nil
})

func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// providers are the stand-ins of one test.
type providers struct {
	t   *testing.T
	dir string
}

// fakeProviders puts the stand-ins first on the PATH. Vault gives one
// password without a lease until the test says otherwise.
func fakeProviders(t *testing.T) *providers {
	t.Helper()
	bin, err := fakeBin()
	if err != nil {
		t.Fatal(err)
	}
	p := &providers{t: t, dir: t.TempDir()}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	t.Setenv(fakeProviderVar, p.dir)
	p.answer("vault.out", `{"data":{"password":"`+fetched+`"}}`)
	return p
}

// fetched is the value the stand-in for vault gives.
const fetched = "fetched-s3cret"

func (p *providers) answer(file, text string) {
	p.t.Helper()
	if err := os.WriteFile(filepath.Join(p.dir, file), []byte(text), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

// calls are the runs of the programs so far.
func (p *providers) calls() []string {
	p.t.Helper()
	data, err := os.ReadFile(filepath.Join(p.dir, "calls"))
	if err != nil && !os.IsNotExist(err) {
		p.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")[:strings.Count(string(data), "\n")]
}

func (p *providers) wantCalls(n int) {
	p.t.Helper()
	if got := p.calls(); len(got) != n {
		p.t.Errorf("%d provider calls, want %d: %q", len(got), n, got)
	}
}
