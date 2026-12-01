package problems

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// paths publishes the paths a tool printed (research R11): relative to the
// directory of the Runefile with forward slashes when inside it, as printed
// otherwise.
type paths struct {
	dir   string   // where the body ran
	roots []string // the Runefile's directory, and the same with links resolved

	modOnce         sync.Once
	modDir, modPath string
}

func newPaths(dir, root string) *paths {
	ps := &paths{dir: dir, roots: []string{root}}
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		ps.roots = append(ps.roots, real)
	}
	return ps
}

// isWindowsAbs reports a Windows absolute path on any host: C:\x, C:/x or
// \\host\share.
func isWindowsAbs(p string) bool {
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') &&
		('a' <= p[0] && p[0] <= 'z' || 'A' <= p[0] && p[0] <= 'Z')
}

// publish returns the path to publish for one a tool printed, reading a
// relative one from base. filepath.Rel compares without case on Windows.
func (ps *paths) publish(printed, base string) string {
	if printed == "" {
		return ""
	}
	abs := printed
	switch {
	case filepath.IsAbs(printed):
	case isWindowsAbs(printed):
		// Absolute for another host: never inside this host's project.
		return printed
	default:
		abs = filepath.Join(base, printed)
	}
	if rel, ok := ps.inside(abs); ok {
		return filepath.ToSlash(rel)
	}
	return printed
}

// inside returns abs relative to the project when it is inside it.
func (ps *paths) inside(abs string) (string, bool) {
	for _, root := range ps.roots {
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		return rel, true
	}
	return "", false
}

// maxGoModBytes bounds the read of a go.mod file.
const maxGoModBytes = 1 << 20

// module returns the Go module the body ran in: the nearest go.mod at or
// above its directory that is not a directory, as the go command finds it.
// It is read once per run.
func (ps *paths) module() (dir, path string) {
	ps.modOnce.Do(func() {
		for d := ps.dir; ; {
			if data, ok := readGoMod(filepath.Join(d, "go.mod")); ok {
				ps.modDir, ps.modPath = d, modulePath(string(data))
				return
			}
			parent := filepath.Dir(d)
			if parent == d {
				return
			}
			d = parent
		}
	})
	return ps.modDir, ps.modPath
}

// readGoMod reads a go.mod file, and says whether one is there. Without
// waiting for a writer: a named pipe the body put in place of go.mod cannot
// stall the call, and it has no module path.
func readGoMod(name string) ([]byte, bool) {
	f, err := os.OpenFile(name, os.O_RDONLY|openNonBlock, 0)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	switch {
	case err != nil:
		return nil, true
	case fi.IsDir():
		return nil, false
	case !fi.Mode().IsRegular():
		return nil, true
	}
	data, _ := io.ReadAll(io.LimitReader(f, maxGoModBytes))
	return data, true
}

// modulePath reads the module line of a go.mod file, quoted or not.
func modulePath(gomod string) string {
	for line := range strings.SplitSeq(gomod, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module")
		if !ok || rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
			continue
		}
		rest, _, _ = strings.Cut(rest, "//")
		rest = strings.TrimSpace(rest)
		if unquoted, err := strconv.Unquote(rest); err == nil {
			return unquoted
		}
		return rest
	}
	return ""
}

// packageDir is the directory of a package of the body's module, or false
// for a package outside it and a path with "." or ".." elements.
func (ps *paths) packageDir(pkg string) (string, bool) {
	modDir, modPath := ps.module()
	var rest string
	switch {
	case modPath == "":
		return "", false
	case pkg == modPath:
	case strings.HasPrefix(pkg, modPath+"/"):
		rest = pkg[len(modPath)+1:]
	default:
		return "", false
	}
	for elem := range strings.SplitSeq(rest, "/") {
		if elem == ".." || elem == "." {
			return "", false
		}
	}
	return filepath.Join(modDir, filepath.FromSlash(rest)), true
}

// packageFile places the file name a Go test printed in its package's
// directory (research R10). It joins only a package path of the module
// without "..", a plain file name, and a result inside the project, and then
// only checks that the file exists (FR-030).
func (ps *paths) packageFile(pkg, name string) (string, bool) {
	dir, ok := ps.packageDir(pkg)
	if !ok || name == "" || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", false
	}
	candidate := filepath.Join(dir, name)
	rel, ok := ps.inside(candidate)
	if !ok {
		return "", false
	}
	if fi, err := os.Stat(candidate); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
