package manager

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tunaflsh/agyplug/internal/config"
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

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	base := t.TempDir()
	paths := config.Paths{
		DataDir:          filepath.Join(base, "data"),
		StoreDir:         filepath.Join(base, "data", "store"),
		StateFile:        filepath.Join(base, "data", "state.json"),
		LockFile:         filepath.Join(base, "data", "state.lock"),
		GlobalPluginsDir: filepath.Join(base, "global-plugins"),
	}
	return New(paths), base
}

func createPluginRemote(t *testing.T, base, name string) (remoteURL, workSrc string) {
	t.Helper()
	remoteDir := filepath.Join(base, name+"-remote.git")
	workSrc = filepath.Join(base, name+"-src")
	runGit(t, "", "init", "--bare", "--initial-branch=main", remoteDir)
	runGit(t, "", "clone", remoteDir, workSrc)

	if err := os.MkdirAll(filepath.Join(workSrc, "skills", "hello"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workSrc, "plugin.json"), []byte(`{"name":"`+name+`","version":"1.0.0","description":"v1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workSrc, "skills", "hello", "SKILL.md"), []byte("---\nname: hello\ndescription: v1\n---\nv1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, workSrc, "add", ".")
	runGit(t, workSrc, "commit", "-m", "v1")
	runGit(t, workSrc, "push", "-u", "origin", "main")
	return "file://" + remoteDir, workSrc
}

func TestEndToEndGitLifecycleWorktreeAndDrift(t *testing.T) {
	setupGitEnv(t)
	mgr, base := newTestManager(t)

	remoteURL, pluginWork := createPluginRemote(t, base, "cua-driver")

	ws1 := filepath.Join(base, "ws1")
	ws2 := filepath.Join(base, "ws2")
	runGit(t, "", "init", "--initial-branch=main", ws1)
	if err := os.WriteFile(filepath.Join(ws1, "README.md"), []byte("ws1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, ws1, "add", "README.md")
	runGit(t, ws1, "commit", "-m", "init ws1")
	runGit(t, ws1, "worktree", "add", "-b", "wt", ws2)

	addRes, err := mgr.Add(AddOptions{Source: remoteURL})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if addRes.Record.ID != "cua-driver" || addRes.Record.Version != "1.0.0" {
		t.Fatalf("unexpected AddResult: %+v", addRes)
	}

	if _, err := mgr.Attach(AttachOptions{PluginID: "cua-driver", Global: true}); err != nil {
		t.Fatalf("Attach global: %v", err)
	}
	if _, err := mgr.Attach(AttachOptions{PluginID: "cua-driver", Workspace: ws1}); err != nil {
		t.Fatalf("Attach ws1: %v", err)
	}
	if _, err := mgr.Attach(AttachOptions{PluginID: "cua-driver", Workspace: ws2}); err != nil {
		t.Fatalf("Attach ws2 worktree: %v", err)
	}

	// Verify git status is clean in both ws1 and worktree ws2 due to info/exclude.
	if st1 := strings.TrimSpace(runGit(t, ws1, "status", "--porcelain")); st1 != "" {
		t.Fatalf("ws1 git status not clean: %q", st1)
	}
	if st2 := strings.TrimSpace(runGit(t, ws2, "status", "--porcelain")); st2 != "" {
		t.Fatalf("ws2 git status not clean: %q", st2)
	}

	// Push v2 upstream.
	if err := os.WriteFile(filepath.Join(pluginWork, "plugin.json"), []byte(`{"name":"cua-driver","version":"2.0.0","description":"v2"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, pluginWork, "add", "plugin.json")
	runGit(t, pluginWork, "commit", "-m", "release v2")
	runGit(t, pluginWork, "push", "origin", "main")

	// --check detects update without mutating store or attachments.
	chk, err := mgr.Update(UpdateOptions{CheckOnly: true})
	if err != nil {
		t.Fatalf("Update --check: %v", err)
	}
	if len(chk) != 1 || !chk[0].UpdateAvailable || chk[0].Updated || chk[0].TotalCommits != 1 {
		t.Fatalf("unexpected check result: %+v", chk)
	}

	// Modify ws1 target locally so update skips ws1 with "modified" while updating global and ws2.
	if err := os.WriteFile(filepath.Join(ws1, ".agents", "plugins", "cua-driver", "LOCAL.txt"), []byte("dirty"), 0o644); err != nil {
		t.Fatal(err)
	}

	upd, err := mgr.Update(UpdateOptions{})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(upd) != 1 || !upd[0].Updated {
		t.Fatalf("unexpected update result: %+v", upd)
	}

	statusMap := map[string]string{}
	for _, sr := range upd[0].SyncResults {
		statusMap[sr.TargetPath] = sr.Status
	}
	if statusMap[filepath.Join(mgr.Paths.GlobalPluginsDir, "cua-driver")] != "synced" {
		t.Fatalf("expected global synced, got %+v", statusMap)
	}
	if statusMap[filepath.Join(ws2, ".agents", "plugins", "cua-driver")] != "synced" {
		t.Fatalf("expected ws2 synced, got %+v", statusMap)
	}
	if statusMap[filepath.Join(ws1, ".agents", "plugins", "cua-driver")] != "modified" {
		t.Fatalf("expected ws1 modified, got %+v", statusMap)
	}

	// Verify ws2 received v2.0.0.
	ws2Manifest, err := os.ReadFile(filepath.Join(ws2, ".agents", "plugins", "cua-driver", "plugin.json"))
	if err != nil || !strings.Contains(string(ws2Manifest), "2.0.0") {
		t.Fatalf("ws2 manifest not updated to v2: %s (%v)", string(ws2Manifest), err)
	}

	// Force sync repairs ws1.
	syncRes, err := mgr.Sync(SyncOptions{PluginIDs: []string{"cua-driver"}, Workspace: ws1, Force: true})
	if err != nil || len(syncRes) != 1 || syncRes[0].Status != "synced" {
		t.Fatalf("Sync --force ws1 = %+v, err=%v", syncRes, err)
	}

	// Remove ws2 worktree directory and test Doctor --prune.
	runGit(t, ws1, "worktree", "remove", "--force", ws2)
	docPre, err := mgr.Doctor(DoctorOptions{})
	if err != nil || docPre.Healthy {
		t.Fatalf("expected Doctor unhealthy for missing ws2: %+v, err=%v", docPre, err)
	}
	docPruned, err := mgr.Doctor(DoctorOptions{Prune: true})
	if err != nil || !docPruned.Healthy || len(docPruned.Pruned) != 1 {
		t.Fatalf("expected Doctor --prune healthy with 1 pruned: %+v, err=%v", docPruned, err)
	}

	// Detach remaining and remove plugin from store.
	if _, err := mgr.Detach(DetachOptions{PluginID: "cua-driver", All: true}); err != nil {
		t.Fatalf("Detach --all: %v", err)
	}
	if _, err := mgr.Remove(RemoveOptions{PluginID: "cua-driver"}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	entries, err := mgr.List(ListOptions{})
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected empty list after remove, got %+v, err=%v", entries, err)
	}
}

func TestMonorepoSubdirAndLocalDevSync(t *testing.T) {
	setupGitEnv(t)
	mgr, base := newTestManager(t)

	// Monorepo git source with plugin in subdir.
	remoteDir := filepath.Join(base, "mono-remote.git")
	monoWork := filepath.Join(base, "mono-src")
	runGit(t, "", "init", "--bare", "--initial-branch=main", remoteDir)
	runGit(t, "", "clone", remoteDir, monoWork)
	subPlug := filepath.Join(monoWork, "plugins", "sub-plug")
	if err := os.MkdirAll(subPlug, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subPlug, "plugin.json"), []byte(`{"name":"sub-plug","version":"0.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, monoWork, "add", ".")
	runGit(t, monoWork, "commit", "-m", "add sub-plug")
	runGit(t, monoWork, "push", "-u", "origin", "main")

	addMono, err := mgr.Add(AddOptions{
		Source:       "file://" + remoteDir,
		Subdir:       "plugins/sub-plug",
		AttachGlobal: true,
	})
	if err != nil {
		t.Fatalf("Add monorepo subdir: %v", err)
	}
	if addMono.Record.ID != "sub-plug" || len(addMono.Attachments) != 1 {
		t.Fatalf("unexpected monorepo result: %+v", addMono)
	}

	// Local plugin dev workflow: add local dir, attach to ws, edit local, run Sync.
	localDir := filepath.Join(base, "dev-plug")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "plugin.json"), []byte(`{"name":"dev-plug","version":"0.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "dev-ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := mgr.Add(AddOptions{Source: localDir, AttachWS: true, Workspace: ws}); err != nil {
		t.Fatalf("Add local: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "plugin.json"), []byte(`{"name":"dev-plug","version":"0.2.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	syncOut, err := mgr.Sync(SyncOptions{PluginIDs: []string{"dev-plug"}})
	if err != nil || len(syncOut) != 1 || syncOut[0].Status != "synced" {
		t.Fatalf("Sync local = %+v, err=%v", syncOut, err)
	}
	gotMan, err := os.ReadFile(filepath.Join(ws, ".agents", "plugins", "dev-plug", "plugin.json"))
	if err != nil || !strings.Contains(string(gotMan), "0.2.0") {
		t.Fatalf("local sync did not update workspace manifest: %s (%v)", string(gotMan), err)
	}

	// Removing local plugin must NEVER delete the user's localDir!
	if _, err := mgr.Remove(RemoveOptions{PluginID: "dev-plug", Force: true}); err != nil {
		t.Fatalf("Remove local force: %v", err)
	}
	if _, err := os.Stat(filepath.Join(localDir, "plugin.json")); err != nil {
		t.Fatalf("local source directory was deleted unexpectedly: %v", err)
	}
}
