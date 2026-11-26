package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestResolvePathsPriority(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/tmp/custom-xdg")
	t.Setenv("AGYPLUG_DATA_DIR", "")
	t.Setenv("AGYPLUG_GLOBAL_PLUGINS_DIR", "")

	p, err := ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if p.DataDir != "/tmp/custom-xdg/agyplug" {
		t.Fatalf("DataDir = %q, want /tmp/custom-xdg/agyplug", p.DataDir)
	}
	if p.StoreDir != "/tmp/custom-xdg/agyplug/store" {
		t.Fatalf("StoreDir = %q", p.StoreDir)
	}

	t.Setenv("AGYPLUG_DATA_DIR", "/tmp/override-agyplug")
	t.Setenv("AGYPLUG_GLOBAL_PLUGINS_DIR", "/tmp/override-global")
	p, err = ResolvePaths()
	if err != nil {
		t.Fatalf("ResolvePaths override: %v", err)
	}
	if p.DataDir != "/tmp/override-agyplug" || p.GlobalPluginsDir != "/tmp/override-global" {
		t.Fatalf("unexpected override paths: %+v", p)
	}
}

func TestResolveWorkspaceRoot(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	repo := t.TempDir()
	cmd := exec.Command("git", "init", "-q", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	if err := os.Chdir(sub); err != nil {
		t.Fatal(err)
	}

	root, gitTop, err := ResolveWorkspaceRoot("", false)
	if err != nil {
		t.Fatalf("ResolveWorkspaceRoot default: %v", err)
	}
	if root != repo || gitTop != repo {
		t.Fatalf("got (%q, %q), want (%q, %q)", root, gitTop, repo, repo)
	}

	rootCWD, gitTopCWD, err := ResolveWorkspaceRoot("", true)
	if err != nil {
		t.Fatalf("ResolveWorkspaceRoot useCWD: %v", err)
	}
	if rootCWD != sub || gitTopCWD != repo {
		t.Fatalf("useCWD got (%q, %q), want (%q, %q)", rootCWD, gitTopCWD, sub, repo)
	}

	rootExp, _, err := ResolveWorkspaceRoot(sub, false)
	if err != nil {
		t.Fatalf("ResolveWorkspaceRoot explicit: %v", err)
	}
	if rootExp != sub {
		t.Fatalf("explicit got %q, want %q", rootExp, sub)
	}
}
