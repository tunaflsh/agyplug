package gitutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func setupIsolatedGitEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test User")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test User")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func runGitRaw(t *testing.T, dir string, args ...string) string {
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

func TestCloneFetchResolveUpdateAndWorktreeExclude(t *testing.T) {
	setupIsolatedGitEnv(t)

	tmp := t.TempDir()
	remoteDir := filepath.Join(tmp, "remote.git")
	workSrc := filepath.Join(tmp, "work-src")
	cloneDir := filepath.Join(tmp, "clone")

	runGitRaw(t, "", "init", "--bare", "--initial-branch=main", remoteDir)
	runGitRaw(t, "", "clone", remoteDir, workSrc)

	if err := os.WriteFile(filepath.Join(workSrc, "README.md"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitRaw(t, workSrc, "add", "README.md")
	runGitRaw(t, workSrc, "commit", "-m", "initial commit")
	runGitRaw(t, workSrc, "push", "-u", "origin", "main")
	runGitRaw(t, workSrc, "tag", "v1.0.0")
	runGitRaw(t, workSrc, "push", "origin", "v1.0.0")

	v1SHA, err := HeadCommit(workSrc)
	if err != nil {
		t.Fatalf("HeadCommit: %v", err)
	}

	if err := Clone("file://"+remoteDir, cloneDir, ""); err != nil {
		t.Fatalf("Clone: %v", err)
	}
	gotSHA, err := HeadCommit(cloneDir)
	if err != nil {
		t.Fatalf("HeadCommit(clone): %v", err)
	}
	if gotSHA != v1SHA {
		t.Fatalf("cloned HEAD = %s, want %s", gotSHA, v1SHA)
	}

	// Push v2 to remote.
	if err := os.WriteFile(filepath.Join(workSrc, "README.md"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitRaw(t, workSrc, "add", "README.md")
	runGitRaw(t, workSrc, "commit", "-m", "second commit")
	runGitRaw(t, workSrc, "push", "origin", "main")
	v2SHA, err := HeadCommit(workSrc)
	if err != nil {
		t.Fatal(err)
	}

	if err := Fetch(cloneDir); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	refName, targetSHA, isBranch, err := ResolveTarget(cloneDir, "")
	if err != nil {
		t.Fatalf("ResolveTarget: %v", err)
	}
	if refName != "main" || targetSHA != v2SHA || !isBranch {
		t.Fatalf("ResolveTarget = (%q, %q, %v), want (main, %s, true)", refName, targetSHA, isBranch, v2SHA)
	}

	commits, total, err := CommitsBetween(cloneDir, v1SHA, targetSHA, 5)
	if err != nil {
		t.Fatalf("CommitsBetween: %v", err)
	}
	if total != 1 || len(commits) != 1 || commits[0].Subject != "second commit" {
		t.Fatalf("CommitsBetween = (%+v, %d), want 1 commit 'second commit'", commits, total)
	}

	if err := UpdateTo(cloneDir, refName, targetSHA, isBranch, false); err != nil {
		t.Fatalf("UpdateTo: %v", err)
	}
	afterSHA, err := HeadCommit(cloneDir)
	if err != nil {
		t.Fatal(err)
	}
	if afterSHA != v2SHA {
		t.Fatalf("after update HEAD = %s, want %s", afterSHA, v2SHA)
	}

	// Test cloning by exact commit SHA.
	shaCloneDir := filepath.Join(tmp, "sha-clone")
	if err := Clone("file://"+remoteDir, shaCloneDir, v1SHA); err != nil {
		t.Fatalf("Clone by SHA: %v", err)
	}
	shaHead, err := HeadCommit(shaCloneDir)
	if err != nil {
		t.Fatal(err)
	}
	if shaHead != v1SHA {
		t.Fatalf("shaClone HEAD = %s, want %s", shaHead, v1SHA)
	}

	// Test TopLevel & ExcludeFile on normal repo and worktree.
	subDir := filepath.Join(workSrc, "nested", "dir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	top, err := TopLevel(subDir)
	if err != nil {
		t.Fatalf("TopLevel: %v", err)
	}
	if top != workSrc {
		t.Fatalf("TopLevel = %q, want %q", top, workSrc)
	}

	wtDir := filepath.Join(tmp, "worktree")
	runGitRaw(t, workSrc, "worktree", "add", "-b", "wt-branch", wtDir)
	wtTop, err := TopLevel(wtDir)
	if err != nil {
		t.Fatalf("TopLevel(wt): %v", err)
	}
	if wtTop != wtDir {
		t.Fatalf("TopLevel(wt) = %q, want %q", wtTop, wtDir)
	}
	wtExclude, err := ExcludeFile(wtDir)
	if err != nil {
		t.Fatalf("ExcludeFile(wt): %v", err)
	}
	wantExclude := filepath.Join(workSrc, ".git", "info", "exclude")
	if wtExclude != wantExclude {
		t.Fatalf("ExcludeFile(wt) = %q, want %q", wtExclude, wantExclude)
	}
}
