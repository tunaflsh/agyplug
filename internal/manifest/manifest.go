package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	// ErrManifestNotFound is returned when no supported plugin manifest exists in a directory.
	ErrManifestNotFound = errors.New("plugin manifest not found")

	manifestCandidates = []string{
		filepath.Join(".antigravity-plugin", "plugin.json"),
		"plugin.json",
		filepath.Join(".gemini-plugin", "plugin.json"),
	}

	validNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	validLogoExts    = map[string]bool{
		".png":  true,
		".svg":  true,
		".jpg":  true,
		".jpeg": true,
		".webp": true,
	}
)

// Manifest holds parsed fields from a plugin's plugin.json manifest.
type Manifest struct {
	Name            string `json:"name"`
	DisplayName     string `json:"displayName,omitempty"`
	Version         string `json:"version,omitempty"`
	Description     string `json:"description,omitempty"`
	Logo            string `json:"logo,omitempty"`
	Disabled        bool   `json:"disabled,omitempty"`
	ManifestRelPath string `json:"-"`
}

// Components summarizes the Antigravity components found inside a plugin directory.
type Components struct {
	Skills            []string `json:"skills"`
	Agents            []string `json:"agents"`
	Rules             []string `json:"rules"`
	HasMCP            bool     `json:"hasMcp"`
	HasHooks          bool     `json:"hasHooks"`
	HasLegacyHooksDir bool     `json:"hasLegacyHooksDir,omitempty"`
}

// Finding represents a built-in validation diagnostic.
type Finding struct {
	Severity string `json:"severity"`
	File     string `json:"file"`
	Message  string `json:"message"`
}

// FindManifest returns the relative path to the highest-precedence manifest in pluginDir.
func FindManifest(pluginDir string) (string, error) {
	for _, rel := range manifestCandidates {
		p := filepath.Join(pluginDir, rel)
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			return rel, nil
		}
	}
	return "", fmt.Errorf("%w in %s", ErrManifestNotFound, pluginDir)
}

// Load reads and parses the plugin manifest and scans bundled Antigravity components.
func Load(pluginDir string) (Manifest, Components, error) {
	rel, err := FindManifest(pluginDir)
	if err != nil {
		return Manifest{}, Components{}, err
	}

	raw, err := os.ReadFile(filepath.Join(pluginDir, rel))
	if err != nil {
		return Manifest{}, Components{}, fmt.Errorf("read %s: %w", rel, err)
	}

	var m Manifest
	cleaned := StripJSONC(raw)
	if err := json.Unmarshal(cleaned, &m); err != nil {
		return Manifest{}, Components{}, fmt.Errorf("parse %s: %w", rel, err)
	}
	m.ManifestRelPath = rel

	comps := scanComponents(pluginDir)
	return m, comps, nil
}

// EffectiveName returns the manifest's declared name or falls back to fallbackDirName.
func (m Manifest) EffectiveName(fallbackDirName string) string {
	if m.Name != "" {
		return m.Name
	}
	return fallbackDirName
}

func scanComponents(pluginDir string) Components {
	var comps Components

	if entries, err := os.ReadDir(filepath.Join(pluginDir, "skills")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillFile := filepath.Join(pluginDir, "skills", e.Name(), "SKILL.md")
			if info, err := os.Stat(skillFile); err == nil && !info.IsDir() {
				comps.Skills = append(comps.Skills, e.Name())
			}
		}
		sort.Strings(comps.Skills)
	}

	if entries, err := os.ReadDir(filepath.Join(pluginDir, "agents")); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			comps.Agents = append(comps.Agents, strings.TrimSuffix(e.Name(), ".md"))
		}
		sort.Strings(comps.Agents)
	}

	if entries, err := os.ReadDir(filepath.Join(pluginDir, "rules")); err == nil {
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			comps.Rules = append(comps.Rules, e.Name())
		}
		sort.Strings(comps.Rules)
	}

	if info, err := os.Stat(filepath.Join(pluginDir, "mcp_config.json")); err == nil && !info.IsDir() {
		comps.HasMCP = true
	}
	if info, err := os.Stat(filepath.Join(pluginDir, "hooks.json")); err == nil && !info.IsDir() {
		comps.HasHooks = true
	} else if info, err := os.Stat(filepath.Join(pluginDir, "hooks", "hooks.json")); err == nil && !info.IsDir() {
		comps.HasLegacyHooksDir = true
	}

	return comps
}

// ValidateBuiltin runs lightweight native manifest and layout checks on pluginDir.
func ValidateBuiltin(pluginDir string) []Finding {
	var findings []Finding

	rel, err := FindManifest(pluginDir)
	if err != nil {
		return []Finding{{
			Severity: "error",
			File:     "plugin.json",
			Message:  "missing plugin manifest (expected .antigravity-plugin/plugin.json, plugin.json, or .gemini-plugin/plugin.json)",
		}}
	}

	raw, err := os.ReadFile(filepath.Join(pluginDir, rel))
	if err != nil {
		return []Finding{{
			Severity: "error",
			File:     rel,
			Message:  fmt.Sprintf("cannot read manifest: %v", err),
		}}
	}

	var m Manifest
	if err := json.Unmarshal(StripJSONC(raw), &m); err != nil {
		return []Finding{{
			Severity: "error",
			File:     rel,
			Message:  fmt.Sprintf("invalid JSON/JSONC: %v", err),
		}}
	}

	if m.Name != "" && !validNamePattern.MatchString(m.Name) {
		findings = append(findings, Finding{
			Severity: "warning",
			File:     rel,
			Message:  fmt.Sprintf("plugin name %q is not lowercase kebab-case", m.Name),
		})
	}
	if m.Version == "" {
		findings = append(findings, Finding{
			Severity: "warning",
			File:     rel,
			Message:  "no version set in manifest",
		})
	}
	if m.Logo != "" {
		if strings.Contains(m.Logo, "://") || filepath.IsAbs(m.Logo) {
			findings = append(findings, Finding{
				Severity: "warning",
				File:     rel,
				Message:  fmt.Sprintf("logo %q must be a relative path inside the plugin directory", m.Logo),
			})
		} else {
			cleanLogo := filepath.Clean(m.Logo)
			ext := strings.ToLower(filepath.Ext(cleanLogo))
			if cleanLogo == ".." || strings.HasPrefix(cleanLogo, ".."+string(filepath.Separator)) {
				findings = append(findings, Finding{
					Severity: "warning",
					File:     rel,
					Message:  fmt.Sprintf("logo %q escapes the plugin directory", m.Logo),
				})
			} else if !validLogoExts[ext] {
				findings = append(findings, Finding{
					Severity: "warning",
					File:     rel,
					Message:  fmt.Sprintf("logo %q has unsupported extension %q", m.Logo, ext),
				})
			} else if info, err := os.Stat(filepath.Join(pluginDir, cleanLogo)); err != nil || info.IsDir() {
				findings = append(findings, Finding{
					Severity: "warning",
					File:     m.Logo,
					Message:  "referenced logo file does not exist",
				})
			}
		}
	}

	for _, jsonFile := range []string{"mcp_config.json", "hooks.json"} {
		full := filepath.Join(pluginDir, jsonFile)
		data, readErr := os.ReadFile(full)
		if readErr != nil {
			continue
		}
		var tmp any
		if jsonErr := json.Unmarshal(StripJSONC(data), &tmp); jsonErr != nil {
			findings = append(findings, Finding{
				Severity: "error",
				File:     jsonFile,
				Message:  fmt.Sprintf("invalid JSON: %v", jsonErr),
			})
		}
	}

	comps := scanComponents(pluginDir)
	if comps.HasLegacyHooksDir {
		findings = append(findings, Finding{
			Severity: "warning",
			File:     "hooks/hooks.json",
			Message:  "native Antigravity plugins load hooks.json from the plugin root, not hooks/hooks.json",
		})
	}

	return findings
}
