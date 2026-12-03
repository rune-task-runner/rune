package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rune-task-runner/rune/internal/style"
)

// A server that is killed cannot stop its services (spec 064 R9). Outside
// the sandbox, where no OS ends a whole tree with the server, a launched
// service leaves a record that its end removes; the next server warns about
// a record whose server is gone and whose service may not be.

// orphanRecord is the record of one service outside the sandbox
// (contracts/records.md).
type orphanRecord struct {
	Task      string    `json:"task"`
	Instance  string    `json:"instance"`
	ServerPid int       `json:"serverPid"`
	Pid       int       `json:"pid"`
	Started   time.Time `json:"started"`
}

// orphanDir is the directory of the records of a project.
func orphanDir(root string) string { return filepath.Join(root, runeDir, "services") }

// writeOrphanRecord writes rec into dir and returns its path.
func writeOrphanRecord(dir string, rec orphanRecord) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, rec.Instance+".json")
	return path, os.WriteFile(path, append(data, '\n'), 0o644)
}

// checkServiceOrphans looks at the records in dir when a server starts. A
// record whose server runs belongs to it. A record whose server is gone is
// removed when its service is gone too, and kept with a warning when the
// service may still run. A record that cannot be read is reported.
func checkServiceOrphans(dir string, warn func(string)) {
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return
	case err == nil && !info.IsDir():
		// Not left to ReadDir: Windows reads a file as an empty directory
		// or a missing one.
		err = errors.New("it is not a directory")
	}
	var entries []fs.DirEntry
	if err == nil {
		entries, err = os.ReadDir(dir)
	}
	if err != nil {
		warn(fmt.Sprintf("the service records in %s cannot be read: %v", dir, err))
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		rec, err := readOrphanRecord(path)
		if err != nil {
			warn(fmt.Sprintf("the service record %s cannot be read: %v", path, err))
			continue
		}
		switch {
		// A record that names this process is an earlier server's whose id
		// this one got, as PID 1 of a container restarted on the same
		// project: no service of this server has started yet.
		case rec.ServerPid != os.Getpid() && processExists(rec.ServerPid):
		case treeExists(rec.Pid):
			warn(fmt.Sprintf("service %q (instance %s) of an earlier server may still be running as %s %d; end it with: %s",
				rec.Task, rec.Instance, treeWord, rec.Pid, endCommand(rec.Pid)))
		default:
			_ = os.Remove(path)
		}
	}
}

func readOrphanRecord(path string) (orphanRecord, error) {
	var rec orphanRecord
	data, err := os.ReadFile(path)
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, err
	}
	if rec.ServerPid <= 0 || rec.Pid <= 0 {
		return rec, errors.New("it names no process")
	}
	return rec, nil
}

// warnServiceOrphans prints the warnings of checkServiceOrphans.
func warnServiceOrphans(w io.Writer, theme style.Theme, dir string) {
	checkServiceOrphans(dir, func(text string) {
		fmt.Fprintf(w, "%s: %s\n", theme.Warning.Render("warning"), text)
	})
}
