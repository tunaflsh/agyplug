package source

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseGitSources(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		ref        string
		subdir     string
		wantURL    string
		wantRef    string
		wantSubdir string
		wantID     string
	}{
		{
			name:    "github shorthand",
			raw:     "WeZZard/antigravity-cua-driver",
			wantURL: "https://github.com/WeZZard/antigravity-cua-driver.git",
			wantID:  "antigravity-cua-driver",
		},
		{
			name:    "github shorthand with ref and prefix",
			raw:     "github:owner/repo@v1.2.3",
			wantURL: "https://github.com/owner/repo.git",
			wantRef: "v1.2.3",
			wantID:  "repo",
		},
		{
			name:       "github tree url",
			raw:        "https://github.com/org/mono/tree/main/plugins/my-plug",
			wantURL:    "https://github.com/org/mono.git",
			wantRef:    "main",
			wantSubdir: "plugins/my-plug",
			wantID:     "my-plug",
		},
		{
			name:       "explicit overrides tree url",
			raw:        "https://github.com/org/mono/tree/main/plugins/a",
			ref:        "dev",
			subdir:     "plugins/b/",
			wantURL:    "https://github.com/org/mono.git",
			wantRef:    "dev",
			wantSubdir: "plugins/b",
			wantID:     "b",
		},
		{
			name:    "scp ssh style",
			raw:     "git@github:tunaflsh/agyplug",
			wantURL: "git@github:tunaflsh/agyplug",
			wantID:  "agyplug",
		},
		{
			name:    "file url",
			raw:     "file:///tmp/some-plugin.git",
			wantURL: "file:///tmp/some-plugin.git",
			wantID:  "some-plugin",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := Parse(tc.raw, tc.ref, tc.subdir)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.raw, err)
			}
			if spec.Type != TypeGit || spec.URL != tc.wantURL || spec.Ref != tc.wantRef || spec.Subdir != tc.wantSubdir || spec.DefaultID != tc.wantID {
				t.Fatalf("got %+v, want url=%q ref=%q subdir=%q id=%q", spec, tc.wantURL, tc.wantRef, tc.wantSubdir, tc.wantID)
			}
		})
	}
}

func TestParseLocalAndErrors(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "plug-sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	spec, err := Parse(dir, "", "plug-sub")
	if err != nil {
		t.Fatalf("Parse local: %v", err)
	}
	if spec.Type != TypeLocal || spec.LocalPath != dir || spec.Subdir != "plug-sub" || spec.DefaultID != "plug-sub" {
		t.Fatalf("unexpected local spec: %+v", spec)
	}

	if _, err := Parse(dir, "main", ""); err == nil {
		t.Fatal("expected error for --ref with local source")
	}
	if _, err := Parse("owner/repo", "", "../escape"); err == nil {
		t.Fatal("expected error for escaping subdir")
	}
	if err := ValidateID("../bad"); err == nil {
		t.Fatal("expected error for ../bad id")
	}
	if err := ValidateID("cua-driver"); err != nil {
		t.Fatalf("ValidateID(cua-driver): %v", err)
	}
}
