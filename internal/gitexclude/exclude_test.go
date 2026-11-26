package gitexclude

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAddListRemovePreservingUserContent(t *testing.T) {
	dir := t.TempDir()
	excludePath := filepath.Join(dir, "info", "exclude")

	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := "# user header\n*.log\n\n# footer comment\n*.tmp\n"
	if err := os.WriteFile(excludePath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Add(excludePath, "/.agents/plugins/cua-driver/"); err != nil {
		t.Fatalf("Add 1: %v", err)
	}
	if err := Add(excludePath, "/.agents/plugins/alpha/"); err != nil {
		t.Fatalf("Add 2: %v", err)
	}
	if err := Add(excludePath, "/.agents/plugins/cua-driver/"); err != nil {
		t.Fatalf("Add dup: %v", err)
	}

	got, err := List(excludePath)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 || got[0] != "/.agents/plugins/alpha/" || got[1] != "/.agents/plugins/cua-driver/" {
		t.Fatalf("List = %v", got)
	}

	if err := Remove(excludePath, "/.agents/plugins/alpha/"); err != nil {
		t.Fatalf("Remove 1: %v", err)
	}
	if err := Remove(excludePath, "/.agents/plugins/cua-driver/"); err != nil {
		t.Fatalf("Remove 2: %v", err)
	}

	afterBytes, err := os.ReadFile(excludePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterBytes) != initial {
		t.Fatalf("after removing all managed entries:\ngot:\n%q\nwant:\n%q", string(afterBytes), initial)
	}
}

func TestAddMissingFileAndRemove(t *testing.T) {
	dir := t.TempDir()
	excludePath := filepath.Join(dir, "info", "exclude")

	if err := Remove(excludePath, "/.agents/plugins/missing/"); err != nil {
		t.Fatalf("Remove on missing file: %v", err)
	}
	if err := Add(excludePath, "/.agents/plugins/cua-driver/"); err != nil {
		t.Fatalf("Add on missing file: %v", err)
	}
	if err := Remove(excludePath, "/.agents/plugins/cua-driver/"); err != nil {
		t.Fatalf("Remove last: %v", err)
	}
	b, err := os.ReadFile(excludePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "" {
		t.Fatalf("expected empty exclude file, got %q", string(b))
	}
}
