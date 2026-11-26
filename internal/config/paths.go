package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tunaflsh/agyplug/internal/gitutil"
)

// Paths holds the filesystem locations used by agyplug.
type Paths struct {
	DataDir          string
	StoreDir         string
	StateFile        string
	LockFile         string
	GlobalPluginsDir string
}

// ResolvePaths computes agyplug's storage and Antigravity global plugin paths.
func ResolvePaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}

	var dataDir string
	if env := os.Getenv("AGYPLUG_DATA_DIR"); env != "" {
		abs, err := filepath.Abs(env)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve AGYPLUG_DATA_DIR: %w", err)
		}
		dataDir = filepath.Clean(abs)
	} else if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		dataDir = filepath.Join(filepath.Clean(xdg), "agyplug")
	} else {
		dataDir = filepath.Join(home, ".local", "share", "agyplug")
	}

	var globalPluginsDir string
	if env := os.Getenv("AGYPLUG_GLOBAL_PLUGINS_DIR"); env != "" {
		abs, err := filepath.Abs(env)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve AGYPLUG_GLOBAL_PLUGINS_DIR: %w", err)
		}
		globalPluginsDir = filepath.Clean(abs)
	} else {
		globalPluginsDir = filepath.Join(home, ".gemini", "config", "plugins")
	}

	return Paths{
		DataDir:          dataDir,
		StoreDir:         filepath.Join(dataDir, "store"),
		StateFile:        filepath.Join(dataDir, "state.json"),
		LockFile:         filepath.Join(dataDir, "state.lock"),
		GlobalPluginsDir: globalPluginsDir,
	}, nil
}

// ResolveWorkspaceRoot determines the workspace root directory and optional git top-level directory.
// When explicit is empty and useCWD is false, it prefers the enclosing git repository root if present.
func ResolveWorkspaceRoot(explicit string, useCWD bool) (root string, gitTopLevel string, err error) {
	target := explicit
	if target == "" {
		target, err = os.Getwd()
		if err != nil {
			return "", "", fmt.Errorf("get working directory: %w", err)
		}
	}

	abs, err := filepath.Abs(target)
	if err != nil {
		return "", "", fmt.Errorf("resolve path %q: %w", target, err)
	}
	abs = filepath.Clean(abs)

	info, err := os.Stat(abs)
	if err != nil {
		return "", "", fmt.Errorf("workspace %q: %w", abs, err)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("workspace %q is not a directory", abs)
	}

	if top, gitErr := gitutil.TopLevel(abs); gitErr == nil && top != "" {
		gitTopLevel = top
	}

	if explicit == "" && !useCWD && gitTopLevel != "" {
		return gitTopLevel, gitTopLevel, nil
	}
	return abs, gitTopLevel, nil
}
