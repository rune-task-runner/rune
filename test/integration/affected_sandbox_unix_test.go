//go:build unix

package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rune-task-runner/rune/internal/affected"
)

// Spec 065 R13: on a confining server the go list queries run inside the
// sandbox, without the network, and narrow the packages there.
func TestSandboxAffectedGo(t *testing.T) {
	requireSandbox(t)
	runefile, files := goExampleFiles(t)
	f := sandboxProject(t, runefile)
	for name, content := range files {
		f.write(t, name, content)
	}
	rcptGit(t, f.dir, "init", "-q")
	rcptGit(t, f.dir, "add", "-A")
	rcptGit(t, f.dir, "commit", "-qm", "init")
	f.write(t, "a/a.go", files["a/a.go"]+"// x\n")

	cs, stderr, _ := f.server(t, nil)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "test__affected", Arguments: map[string]any{"dryRun": true}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v\n%s", err, res, stderr.String())
	}
	var structured struct {
		Affected affected.Report `json:"affected"`
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &structured); err != nil {
		t.Fatal(err)
	}
	d := structured.Affected.Decisions[0]
	var args []string
	if d.Packages != nil {
		for _, p := range d.Packages.Selected {
			args = append(args, p.Arg)
		}
	}
	if d.Packages == nil || d.Packages.Whole || !slices.Equal(args, []string{"./a", "./b", "./c"}) {
		t.Fatalf("packages %+v\n%s", d.Packages, stderr.String())
	}
	text, isError := callText(t, cs, "test__affected", nil)
	if isError || !strings.HasPrefix(text, "test: ran 3 of 4 packages (changes since HEAD)\n") || !strings.Contains(text, "example.com/affected/c") || strings.Contains(text, "example.com/affected/d") {
		t.Errorf("run: %v %q", isError, text)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "go.sum")); err == nil {
		t.Error("the query wrote go.sum")
	}
}
