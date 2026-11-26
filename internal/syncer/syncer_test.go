package syncer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSyncPermissionsDriftAndRemove(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	ws := filepath.Join(tmp, "ws")
	target := filepath.Join(ws, ".agents", "plugins", "demo")

	if err := os.MkdirAll(filepath.Join(src, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(`{"name":"demo","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "scripts", "run.sh"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Sync(SyncOptions{
		PluginID:   "demo",
		SourceType: "git",
		Source:     "https://example.com/demo.git",
		Commit:     "1111111",
		SourceDir:  src,
		TargetDir:  target,
	})
	if err != nil {
		t.Fatalf("Sync 1: %v", err)
	}
	if !res.Changed || res.ContentHash == "" {
		t.Fatalf("unexpected sync result: %+v", res)
	}

	// .git must not be copied; executable bit on run.sh must be preserved.
	if _, err := os.Stat(filepath.Join(target, ".git")); !os.IsNotExist(err) {
		t.Fatalf(".git should not exist in materialized target")
	}
	shInfo, err := os.Stat(filepath.Join(target, "scripts", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if shInfo.Mode()&0o111 == 0 {
		t.Fatalf("expected executable bit preserved on run.sh, mode=%v", shInfo.Mode())
	}

	// Modify target locally -> Sync without Force must fail with ErrTargetModified.
	if err := os.WriteFile(filepath.Join(target, "scripts", "run.sh"), []byte("#!/bin/sh\necho edited\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(SyncOptions{
		PluginID:      "demo",
		SourceType:    "git",
		Source:        "https://example.com/demo.git",
		Commit:        "2222222",
		SourceDir:     src,
		TargetDir:     target,
		ExpectedHash:  res.ContentHash,
		ExpectedOwned: true,
	}); !errors.Is(err, ErrTargetModified) {
		t.Fatalf("expected ErrTargetModified, got %v", err)
	}

	// Remove without force fails; with force removes and prunes empty .agents dirs.
	if err := RemoveTarget(target, res.ContentHash, true, false); !errors.Is(err, ErrTargetModified) {
		t.Fatalf("RemoveTarget without force got %v, want ErrTargetModified", err)
	}
	if err := RemoveTarget(target, res.ContentHash, true, true); err != nil {
		t.Fatalf("RemoveTarget force: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("expected empty .agents directory to be pruned")
	}
}

func TestSyncRejectsUnmanagedAndEscapingSymlink(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	outside := filepath.Join(tmp, "secret.txt")
	target := filepath.Join(tmp, "ws", ".agents", "plugins", "demo")

	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(`{"name":"demo"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Existing unmanaged dir must block Sync unless Force is set.
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "plugin.json"), []byte(`{"name":"handwritten"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(SyncOptions{
		PluginID:   "demo",
		SourceType: "local",
		Source:     src,
		SourceDir:  src,
		TargetDir:  target,
	}); !errors.Is(err, ErrUnmanagedTarget) {
		t.Fatalf("expected ErrUnmanagedTarget, got %v", err)
	}

	// Escaping symlink in source must fail.
	if err := os.Symlink("../secret.txt", filepath.Join(src, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(SyncOptions{
		PluginID:   "demo",
		SourceType: "local",
		Source:     src,
		SourceDir:  src,
		TargetDir:  target,
		Force:      true,
	}); err == nil {
		t.Fatal("expected escaping symlink error")
	}
}
