package gitexclude

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	startMarker = "# agyplug managed start"
	endMarker   = "# agyplug managed end"
)

// Add adds pattern to the agyplug-managed block in excludeFile, creating the file if needed.
func Add(excludeFile, pattern string) error {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return fmt.Errorf("exclude pattern cannot be empty")
	}
	before, managed, after, _, err := readParts(excludeFile)
	if err != nil {
		return err
	}
	for _, p := range managed {
		if p == pattern {
			return nil
		}
	}
	managed = append(managed, pattern)
	sort.Strings(managed)
	return writeParts(excludeFile, before, managed, after)
}

// Remove deletes pattern from the agyplug-managed block in excludeFile.
// If the managed block becomes empty, the markers are removed cleanly.
func Remove(excludeFile, pattern string) error {
	pattern = strings.TrimSpace(pattern)
	before, managed, after, exists, err := readParts(excludeFile)
	if err != nil {
		return err
	}
	if !exists || len(managed) == 0 {
		return nil
	}
	var next []string
	changed := false
	for _, p := range managed {
		if p == pattern {
			changed = true
			continue
		}
		next = append(next, p)
	}
	if !changed {
		return nil
	}
	sort.Strings(next)
	return writeParts(excludeFile, before, next, after)
}

// List returns the patterns currently inside the agyplug-managed block in excludeFile.
func List(excludeFile string) ([]string, error) {
	_, managed, _, exists, err := readParts(excludeFile)
	if err != nil || !exists {
		return nil, err
	}
	return managed, nil
}

func readParts(excludeFile string) (before, managed, after []string, exists bool, err error) {
	raw, err := os.ReadFile(excludeFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil, false, nil
		}
		return nil, nil, nil, false, fmt.Errorf("read %s: %w", excludeFile, err)
	}

	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	normalized = strings.TrimSuffix(normalized, "\n")
	var lines []string
	if normalized != "" {
		lines = strings.Split(normalized, "\n")
	}

	state := 0 // 0: before, 1: inside, 2: after
	seen := make(map[string]bool)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch state {
		case 0:
			if trimmed == startMarker {
				state = 1
				continue
			}
			before = append(before, line)
		case 1:
			if trimmed == endMarker {
				state = 2
				continue
			}
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") && !seen[trimmed] {
				seen[trimmed] = true
				managed = append(managed, trimmed)
			}
		case 2:
			after = append(after, line)
		}
	}
	return before, managed, after, true, nil
}

func writeParts(excludeFile string, before, managed, after []string) error {
	if err := os.MkdirAll(filepath.Dir(excludeFile), 0o755); err != nil {
		return fmt.Errorf("create exclude directory: %w", err)
	}

	var out []string
	out = append(out, before...)

	if len(managed) > 0 {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, startMarker)
		out = append(out, managed...)
		out = append(out, endMarker)
		if len(after) > 0 && after[0] != "" {
			out = append(out, "")
		}
	} else {
		// Trim redundant blank lines left at the seam when removing the block.
		for len(out) > 0 && out[len(out)-1] == "" && (len(after) == 0 || after[0] == "") {
			out = out[:len(out)-1]
		}
	}
	out = append(out, after...)

	var content string
	if len(out) > 0 {
		content = strings.Join(out, "\n") + "\n"
	}

	tmp, err := os.CreateTemp(filepath.Dir(excludeFile), ".exclude-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp exclude file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, excludeFile); err != nil {
		return err
	}
	cleanup = false
	return nil
}
