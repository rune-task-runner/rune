package problems

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPublish(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	ps := newPaths(sub, root)
	cases := []struct{ printed, base, want string }{
		{"a.go", sub, "sub/a.go"},
		{"./a.go", sub, "sub/a.go"},
		{"../top.go", sub, "top.go"},
		{"src/my file.ts", root, "src/my file.ts"},
		{filepath.Join(root, "x", "y.js"), sub, "x/y.js"},
		{"../../outside.go", sub, "../../outside.go"},
		{"", sub, ""},
	}
	for _, c := range cases {
		if got := ps.publish(c.printed, c.base); got != c.want {
			t.Errorf("publish(%q, %q) = %q, want %q", c.printed, c.base, got, c.want)
		}
	}
	outside := filepath.Join(filepath.Dir(root), "elsewhere.go")
	if got := ps.publish(outside, sub); got != outside {
		t.Errorf("publish(%q) = %q, want it unchanged", outside, got)
	}
}

// A path printed through the resolved form of the project's directory is
// inside it (macOS /tmp is /private/tmp).
func TestPublishThroughLink(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	ps := newPaths(link, link)
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if got := ps.publish(filepath.Join(resolved, "src", "app.js"), link); got != "src/app.js" {
		t.Errorf("publish through the link = %q", got)
	}
}

func TestWindowsAbsolute(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\work\a.ts`:      true,
		`c:/work/a.ts`:      true,
		`\\host\share\a.ts`: true,
		`C:a.ts`:            false,
		`1:\a`:              false,
		`src\a.ts`:          false,
		`/abs`:              false,
	} {
		if got := isWindowsAbs(p); got != want {
			t.Errorf("isWindowsAbs(%q) = %v", p, got)
		}
	}
	if runtime.GOOS != "windows" {
		ps := newPaths(t.TempDir(), t.TempDir())
		if got := ps.publish(`C:\work\app\main.go`, ps.dir); got != `C:\work\app\main.go` {
			t.Errorf("a Windows path on %s = %q, want it as printed", runtime.GOOS, got)
		}
	}
}

func TestModulePath(t *testing.T) {
	cases := map[string]string{
		"module example.com/app\n\ngo 1.27\n":       "example.com/app",
		"// c\nmodule \"example.com/q\"\n":          "example.com/q",
		"module\texample.com/tab // comment\n":      "example.com/tab",
		"go 1.27\n":                                 "",
		"modules example.com/no\n":                  "",
		"  module   example.com/spaced  \r\ngo 1\n": "example.com/spaced",
	}
	for in, want := range cases {
		if got := modulePath(in); got != want {
			t.Errorf("modulePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPackageFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/app\n")
	writeFile(t, filepath.Join(root, "internal", "parse", "parse_test.go"), "package parse\n")
	writeFile(t, filepath.Join(root, "root_test.go"), "package app\n")
	if err := os.MkdirAll(filepath.Join(root, "tools", "dir.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The body ran in a subdirectory: the module is found above it.
	ps := newPaths(filepath.Join(root, "internal"), root)
	cases := []struct {
		pkg, name, want string
		ok              bool
	}{
		{"example.com/app/internal/parse", "parse_test.go", "internal/parse/parse_test.go", true},
		{"example.com/app", "root_test.go", "root_test.go", true},
		{"example.com/app/internal/parse", "missing_test.go", "", false},
		{"example.com/other/parse", "parse_test.go", "", false},
		{"example.com/application", "root_test.go", "", false},
		{"example.com/app/../../etc", "passwd", "", false},
		{"example.com/app/./internal/parse", "parse_test.go", "", false},
		{"example.com/app/internal/parse", "../parse_test.go", "", false},
		{"example.com/app/internal/parse", "..", "", false},
		{"example.com/app/tools", "dir.go", "", false},
		{"", "x.go", "", false},
	}
	for _, c := range cases {
		got, ok := ps.packageFile(c.pkg, c.name)
		if got != c.want || ok != c.ok {
			t.Errorf("packageFile(%q, %q) = %q, %v, want %q, %v", c.pkg, c.name, got, ok, c.want, c.ok)
		}
	}
	none := newPaths(t.TempDir(), t.TempDir())
	if _, ok := none.packageFile("example.com/app", "x.go"); ok {
		t.Error("found a file without a module")
	}
}

// A named pipe in the place of go.mod cannot stall the call, and maps no
// package.
func TestPackageFileGoModPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no named pipes in the file system")
	}
	root := t.TempDir()
	if err := mkfifo(filepath.Join(root, "go.mod")); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	writeFile(t, filepath.Join(root, "a_test.go"), "package app\n")
	ps := newPaths(root, root)
	done := make(chan bool)
	go func() {
		_, ok := ps.packageFile("example.com/app", "a_test.go")
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Error("placed a file with no module path")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reading a named pipe as go.mod stalled")
	}
}

// A module whose directory is outside the project places nothing.
func TestPackageFileOutsideProject(t *testing.T) {
	mod := t.TempDir()
	writeFile(t, filepath.Join(mod, "go.mod"), "module example.com/app\n")
	writeFile(t, filepath.Join(mod, "a_test.go"), "package app\n")
	project := filepath.Join(mod, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	ps := newPaths(project, project)
	if got, ok := ps.packageFile("example.com/app", "a_test.go"); ok {
		t.Errorf("placed %q outside the project", got)
	}
}

// A directory named go.mod is not a module: the search goes on above it, as
// the go command's does.
func TestModuleSkipsGoModDirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/app\n")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "go.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	ps := newPaths(sub, root)
	if dir, path := ps.module(); dir != root || path != "example.com/app" {
		t.Errorf("module() = %q, %q", dir, path)
	}
}

func TestReadGoMod(t *testing.T) {
	dir := t.TempDir()
	if _, ok := readGoMod(filepath.Join(dir, "go.mod")); ok {
		t.Error("a missing go.mod was found")
	}
	if err := os.Mkdir(filepath.Join(dir, "go.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := readGoMod(filepath.Join(dir, "go.mod")); ok {
		t.Error("a directory was read as go.mod")
	}
	file := filepath.Join(t.TempDir(), "go.mod")
	writeFile(t, file, "module example.com/app\n")
	if data, ok := readGoMod(file); !ok || string(data) != "module example.com/app\n" {
		t.Errorf("readGoMod = %q, %v", data, ok)
	}
}
