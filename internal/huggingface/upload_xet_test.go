package huggingface

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// newXetClient is a client that sends every file through the Xet command.
// A script replaces that command, unless it is "".
func newXetClient(script string) *Client {
	c := NewClient(hubToken)
	c.lfsMaxBytes = 1
	if script != "" {
		c.xetCmdFn = func(context.Context, string, string, string, string) (string, []string, error) {
			return "/bin/sh", []string{"-c", script}, nil
		}
	}
	return c
}

var xetFiles = []UploadFile{{PathInRepo: "demo.rad", Content: []byte("0123456789")}}

// A failed Xet process gives its last output lines, without the token it
// has in its environment and without signatures.
func TestXetUploadFails(t *testing.T) {
	var events []UploadProgress
	res, err := newXetClient(`
		i=0; while [ $i -lt 20 ]; do echo "noise $i"; i=$((i+1)); done
		echo "GET https://hf.co/api (Authorization: Bearer $HF_TOKEN) failed"
		echo "error sending request for url (https://cas.example.com/shard?X-Amz-Signature=sekret)" >&2
		exit 3`).UploadFiles(context.Background(), "alice/demo", "", "", xetFiles, func(p UploadProgress) { events = append(events, p) })
	if err == nil || res != (CommitResult{}) {
		t.Fatalf("res = %+v, err = %v, want an error", res, err)
	}
	msg := err.Error()
	for _, want := range []string{"exit status 3", "Bearer HIDDEN", "https://cas.example.com/shard?xxxxx", "noise 19"} {
		if !strings.Contains(msg, want) {
			t.Errorf("%q is not in the error:\n%s", want, msg)
		}
	}
	for _, not := range []string{hubToken, "sekret", "noise 1\n"} {
		if strings.Contains(msg, not) {
			t.Errorf("%q is in the error:\n%s", not, msg)
		}
	}
	for _, e := range events {
		if e.Stage == "done" {
			t.Error("the failed upload was reported as done")
		}
	}
}

func TestXetCommandMissing(t *testing.T) {
	c := newXetClient("")
	c.xetCmdFn = func(context.Context, string, string, string, string) (string, []string, error) {
		return filepath.Join(t.TempDir(), "gone"), nil, nil
	}
	if _, err := c.UploadFiles(context.Background(), "alice/demo", "", "", xetFiles, nil); err == nil || !strings.Contains(err.Error(), "start Hugging Face Xet upload") {
		t.Errorf("err = %v", err)
	}
}

// uv runs the upload as a child process and passes SIGTERM on to it. A
// cancel must stop the child too, and must not wait for the upload to end.
func TestXetUploadCancelled(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child-stopped")
	c := newXetClient(`
		sh -c 'trap "echo > ` + marker + `; exit 143" TERM; echo "10%"; while :; do sleep 0.05; done' &
		child=$!
		trap 'kill -TERM $child; wait $child; exit 143' TERM
		wait $child`)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	res, err := c.UploadFiles(ctx, "alice/demo", "", "", xetFiles, func(p UploadProgress) {
		if p.Percent == 10 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || res != (CommitResult{}) {
		t.Errorf("res = %+v, err = %v, want context.Canceled", res, err)
	}
	if took := time.Since(start); took >= xetStopDelay {
		t.Errorf("the cancel took %s", took)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the child process was not stopped: %v", err)
	}
}

// fakeTool puts an executable shell script on a PATH of its own.
func fakeTool(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// The Python packages get the write token, so a run must name their exact
// versions.
func TestXetCommandPinsVersions(t *testing.T) {
	exact := regexp.MustCompile(`^[a-z_\[\]]+==\d+\.\d+\.\d+$`)
	for _, pkg := range []string{xetHubPackage, xetPackage} {
		if !exact.MatchString(pkg) {
			t.Errorf("%q does not name one stable version", pkg)
		}
	}
	for tool, want := range map[string]string{
		"uv":  "run --no-project --with " + xetHubPackage + " --with " + xetPackage + " python -c ",
		"uvx": "--from " + xetHubPackage + " --with " + xetPackage + " hf upload alice/demo /stage . ",
		"hf":  "upload alice/demo /stage . --repo-type model --revision main --commit-message msg",
	} {
		t.Run(tool, func(t *testing.T) {
			fakeTool(t, tool, "")
			bin, args, err := xetCommand("alice/demo", "/stage", "main", "msg")
			if err != nil || filepath.Base(bin) != tool || !strings.HasPrefix(strings.Join(args, " "), want) {
				t.Errorf("%s %q, err = %v, want arguments %q", bin, args, err, want)
			}
		})
	}
	t.Setenv("PATH", t.TempDir())
	if _, _, err := xetCommand("alice/demo", "/stage", "main", "msg"); err == nil || !strings.Contains(err.Error(), "neither") {
		t.Errorf("no tool: err = %v", err)
	}
}

// xetUploadScript runs against a stand-in for huggingface_hub that has the
// names of the pinned release: the arguments reach upload_folder, and the
// progress and the commit come back.
func TestXetUploadScript(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	pkg := filepath.Join(t.TempDir(), "huggingface_hub")
	if err := os.Mkdir(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"_upload_pipeline.py": `
class _LiveDisplay:
    def new_xet_callback(self):
        return None
`,
		"__init__.py": `
import os
from types import SimpleNamespace as NS

class HfApi:
    def upload_folder(self, *, folder_path, repo_id, repo_type, revision, commit_message):
        from ._upload_pipeline import _LiveDisplay
        assert (repo_id, repo_type, revision, commit_message) == ("alice/demo", "model", "dev", "Add demo")
        assert os.listdir(folder_path) == ["demo.rad"] and os.environ["HF_TOKEN"]
        report = NS(total_bytes=10, total_bytes_completed=10, total_bytes_completion_rate=None,
                    total_transfer_bytes=8, total_transfer_bytes_completed=4,
                    total_transfer_bytes_completion_rate=2e6, shard=NS(total_shards=1, total_shards_completed=0))
        _LiveDisplay().new_xet_callback()(report, {})
        return NS(oid="c0ffee", commit_url="https://huggingface.co/alice/demo/commit/c0ffee")
`,
	} {
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PYTHONPATH", filepath.Dir(pkg))
	t.Setenv("PYTHONDONTWRITEBYTECODE", "1")

	c := newXetClient("")
	c.xetCmdFn = func(_ context.Context, repoID, stageDir, branch, msg string) (string, []string, error) {
		return python, []string{"-c", xetUploadScript, repoID, stageDir, branch, msg}, nil
	}
	var details []string
	res, err := c.UploadFiles(context.Background(), "alice/demo", "dev", "Add demo", xetFiles, func(p UploadProgress) { details = append(details, p.Detail) })
	if err != nil {
		t.Fatal(err)
	}
	if res.CommitSHA != "c0ffee" || res.CommitURL != "https://huggingface.co/alice/demo/commit/c0ffee" {
		t.Errorf("res = %+v", res)
	}
	if all := strings.Join(details, "\n"); !strings.Contains(all, "Uploaded 4 B / 8 B") || !strings.Contains(all, "2.0 MB/s") {
		t.Errorf("no transfer progress in %q", details)
	}
}
