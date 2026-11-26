package manifest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStripJSONC(t *testing.T) {
	input := `{
  // single line comment
  "name": "my-plugin",
  "homepage": "https://example.com/a//b/*not-a-comment*/",
  /* multi-line
     comment */
  "tags": [
    "one",
    "two", // trailing comma with comment
  ],
  "escaped": "quote \" // still string",
}`

	cleaned := StripJSONC([]byte(input))
	var parsed map[string]any
	if err := json.Unmarshal(cleaned, &parsed); err != nil {
		t.Fatalf("json.Unmarshal failed: %v\ncleaned:\n%s", err, string(cleaned))
	}
	if parsed["homepage"] != "https://example.com/a//b/*not-a-comment*/" {
		t.Fatalf("url inside string mutated: %v", parsed["homepage"])
	}
	if parsed["escaped"] != `quote " // still string` {
		t.Fatalf("escaped string mutated: %v", parsed["escaped"])
	}
}

func TestManifestPrecedenceAndComponents(t *testing.T) {
	dir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(dir, ".antigravity-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"name":"root-name","version":"0.1.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".antigravity-plugin", "plugin.json"), []byte(`{"name":"agy-name","version":"1.2.3","description":"hi"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{
		"skills/beta/SKILL.md",
		"skills/alpha/SKILL.md",
		"agents/helper.md",
		"rules/AGENTS.md",
		"mcp_config.json",
		"hooks/hooks.json",
	} {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m, comps, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m.Name != "agy-name" || m.Version != "1.2.3" || m.ManifestRelPath != filepath.Join(".antigravity-plugin", "plugin.json") {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if len(comps.Skills) != 2 || comps.Skills[0] != "alpha" || comps.Skills[1] != "beta" {
		t.Fatalf("unexpected skills: %+v", comps.Skills)
	}
	if len(comps.Agents) != 1 || comps.Agents[0] != "helper" {
		t.Fatalf("unexpected agents: %+v", comps.Agents)
	}
	if len(comps.Rules) != 1 || comps.Rules[0] != "AGENTS.md" {
		t.Fatalf("unexpected rules: %+v", comps.Rules)
	}
	if !comps.HasMCP || comps.HasHooks || !comps.HasLegacyHooksDir {
		t.Fatalf("unexpected flags: %+v", comps)
	}

	findings := ValidateBuiltin(dir)
	var sawLegacyHooks bool
	for _, f := range findings {
		if f.File == "hooks/hooks.json" && f.Severity == "warning" {
			sawLegacyHooks = true
		}
		if f.Severity == "error" {
			t.Fatalf("unexpected validation error: %+v", f)
		}
	}
	if !sawLegacyHooks {
		t.Fatalf("expected warning for hooks/hooks.json, got %+v", findings)
	}
}

func TestValidateBuiltinErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"name":"Bad Name","logo":"../outside.png"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mcp_config.json"), []byte(`{broken`), 0o644); err != nil {
		t.Fatal(err)
	}

	findings := ValidateBuiltin(dir)
	var hasMCPError, hasNameWarn, hasLogoWarn bool
	for _, f := range findings {
		switch {
		case f.File == "mcp_config.json" && f.Severity == "error":
			hasMCPError = true
		case f.File == "plugin.json" && f.Severity == "warning" && f.Message != "":
			if f.Message == `plugin name "Bad Name" is not lowercase kebab-case` {
				hasNameWarn = true
			}
			if f.Message == `logo "../outside.png" escapes the plugin directory` {
				hasLogoWarn = true
			}
		}
	}
	if !hasMCPError || !hasNameWarn || !hasLogoWarn {
		t.Fatalf("missing expected findings: %+v", findings)
	}
}
