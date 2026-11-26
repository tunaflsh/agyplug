package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func setupGitEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test User")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test User")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
}

func TestFlagInterleaving(t *testing.T) {
	var global bool
	var ws string
	fp := newFlagParser()
	fp.Bool(&global, "--global", "-g")
	fp.String(&ws, "--workspace", "-w")

	pos, err := fp.Parse([]string{"cua-driver", "-g", "--workspace=/tmp/ws"})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(pos) != 1 || pos[0] != "cua-driver" || !global || ws != "/tmp/ws" {
		t.Fatalf("unexpected parse result: pos=%v global=%v ws=%q", pos, global, ws)
	}
}

func TestCLILifecycleAndJSON(t *testing.T) {
	setupGitEnv(t)

	tmp := t.TempDir()
	t.Setenv("AGYPLUG_DATA_DIR", filepath.Join(tmp, "data"))
	t.Setenv("AGYPLUG_GLOBAL_PLUGINS_DIR", filepath.Join(tmp, "global-plugins"))

	// Create git plugin remote.
	remoteDir := filepath.Join(tmp, "remote.git")
	srcDir := filepath.Join(tmp, "plugin-src")
	runGit(t, "", "init", "--bare", "--initial-branch=main", remoteDir)
	runGit(t, "", "clone", remoteDir, srcDir)
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), []byte(`{"name":"demo-plug","version":"1.0.0","description":"demo"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, srcDir, "add", "plugin.json")
	runGit(t, srcDir, "commit", "-m", "v1")
	runGit(t, srcDir, "push", "-u", "origin", "main")

	ws := filepath.Join(tmp, "ws")
	runGit(t, "", "init", "--initial-branch=main", ws)

	execCLI := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := Run(args, "test", &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	if code, _, errOut := execCLI("version"); code != 0 {
		t.Fatalf("version failed: %s", errOut)
	}
	if code, _, errOut := execCLI("add", "file://"+remoteDir, "--attach", "--workspace", ws); code != 0 {
		t.Fatalf("add failed: %s", errOut)
	}
	if code, out, errOut := execCLI("list", "--json", "--workspace", ws); code != 0 {
		t.Fatalf("list --json failed: %s", errOut)
	} else {
		var entries []map[string]any
		if err := json.Unmarshal([]byte(out), &entries); err != nil || len(entries) != 1 {
			t.Fatalf("unexpected list json: %s (%v)", out, err)
		}
	}
	if code, out, errOut := execCLI("attach", "demo-plug", "-g"); code != 0 || !strings.Contains(out, "Attached demo-plug") {
		t.Fatalf("attach -g failed (code=%d): out=%q err=%q", code, out, errOut)
	}
	if code, out, errOut := execCLI("status", "--json"); code != 0 || !strings.Contains(out, `"in-sync"`) {
		t.Fatalf("status --json failed (code=%d): out=%q err=%q", code, out, errOut)
	}
	if code, _, errOut := execCLI("doctor"); code != 0 {
		t.Fatalf("doctor failed: %s", errOut)
	}
	if code, _, errOut := execCLI("detach", "demo-plug", "--all"); code != 0 {
		t.Fatalf("detach --all failed: %s", errOut)
	}
	if code, _, errOut := execCLI("remove", "demo-plug"); code != 0 {
		t.Fatalf("remove failed: %s", errOut)
	}
}
