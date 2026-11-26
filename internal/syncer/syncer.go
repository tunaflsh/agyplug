package syncer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	MarkerFile          = ".agyplug.json"
	MarkerSchemaVersion = 1
)

var (
	ErrUnmanagedTarget = errors.New("target directory already exists and is not managed by agyplug (use --force to overwrite)")
	ErrTargetModified  = errors.New("target directory has local modifications (use --force to overwrite)")
)

// Marker is written inside each materialized plugin directory so agyplug can verify ownership and drift.
type Marker struct {
	SchemaVersion int       `json:"schemaVersion"`
	PluginID      string    `json:"pluginId"`
	SourceType    string    `json:"sourceType"`
	Source        string    `json:"source"`
	Ref           string    `json:"ref,omitempty"`
	Subdir        string    `json:"subdir,omitempty"`
	Commit        string    `json:"commit,omitempty"`
	ContentHash   string    `json:"contentHash"`
	SyncedAt      time.Time `json:"syncedAt"`
}

// TargetInfo describes the current filesystem state of a target plugin directory.
type TargetInfo struct {
	Exists      bool
	IsDir       bool
	HasMarker   bool
	Marker      Marker
	CurrentHash string
}

// SyncOptions configures materializing a plugin directory into TargetDir.
type SyncOptions struct {
	PluginID      string
	SourceType    string
	Source        string
	Ref           string
	Subdir        string
	Commit        string
	SourceDir     string
	TargetDir     string
	ExpectedHash  string
	ExpectedOwned bool
	Force         bool
}

// SyncResult reports the outcome of a Sync operation.
type SyncResult struct {
	ContentHash string
	Changed     bool
	SyncedAt    time.Time
}

// InspectTarget reads the target directory's marker and live content hash.
func InspectTarget(targetDir string) (TargetInfo, error) {
	info, err := os.Lstat(targetDir)
	if err != nil {
		if os.IsNotExist(err) {
			return TargetInfo{}, nil
		}
		return TargetInfo{}, fmt.Errorf("stat %s: %w", targetDir, err)
	}

	out := TargetInfo{
		Exists: true,
		IsDir:  info.IsDir() && info.Mode()&os.ModeSymlink == 0,
	}
	if !out.IsDir {
		return out, nil
	}

	markerRaw, err := os.ReadFile(filepath.Join(targetDir, MarkerFile))
	if err == nil {
		var m Marker
		if jsonErr := json.Unmarshal(markerRaw, &m); jsonErr == nil && m.PluginID != "" {
			out.HasMarker = true
			out.Marker = m
		}
	}

	hash, err := HashDir(targetDir)
	if err != nil {
		return out, err
	}
	out.CurrentHash = hash
	return out, nil
}

// HashDir computes a deterministic sha256 digest of a plugin directory, ignoring .git, .agyplug.json, and .DS_Store.
// It also rejects symlinks whose target escapes dir.
func HashDir(dir string) (string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}

	evalRoot, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve root %s: %w", dir, err)
	}

	type entry struct {
		rel  string
		mode fs.FileMode
		abs  string
	}
	var entries []entry

	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == dir {
			return nil
		}
		name := d.Name()
		if shouldSkipName(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		linfo, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if linfo.Mode()&os.ModeSymlink != 0 {
			if err := validateInternalSymlink(dir, evalRoot, p, rel); err != nil {
				return err
			}
		}
		entries = append(entries, entry{
			rel:  relSlash,
			mode: linfo.Mode(),
			abs:  p,
		})
		return nil
	})
	if err != nil {
		return "", err
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].rel < entries[j].rel
	})

	h := sha256.New()
	for _, e := range entries {
		switch {
		case e.mode&os.ModeSymlink != 0:
			target, err := os.Readlink(e.abs)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "L\x00%s\x00%s\x00", e.rel, filepath.ToSlash(target))
		case e.mode.IsDir():
			fmt.Fprintf(h, "D\x00%s\x00", e.rel)
		default:
			execBit := "0"
			if e.mode&0o111 != 0 {
				execBit = "1"
			}
			f, err := os.Open(e.abs)
			if err != nil {
				return "", err
			}
			fInfo, err := f.Stat()
			if err != nil {
				_ = f.Close()
				return "", err
			}
			fmt.Fprintf(h, "F\x00%s\x00%s\x00%d\x00", e.rel, execBit, fInfo.Size())
			if _, err := io.Copy(h, f); err != nil {
				_ = f.Close()
				return "", err
			}
			if err := f.Close(); err != nil {
				return "", err
			}
		}
	}

	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// Sync atomically materializes opts.SourceDir into opts.TargetDir with ownership and drift verification.
func Sync(opts SyncOptions) (SyncResult, error) {
	if opts.PluginID == "" {
		return SyncResult{}, fmt.Errorf("plugin ID is required")
	}
	srcInfo, err := os.Stat(opts.SourceDir)
	if err != nil {
		return SyncResult{}, fmt.Errorf("source directory %s: %w", opts.SourceDir, err)
	}
	if !srcInfo.IsDir() {
		return SyncResult{}, fmt.Errorf("source %s is not a directory", opts.SourceDir)
	}

	existing, err := InspectTarget(opts.TargetDir)
	if err != nil && !opts.Force {
		return SyncResult{}, err
	}

	if existing.Exists {
		if !existing.IsDir {
			if !opts.Force {
				return SyncResult{}, ErrUnmanagedTarget
			}
		} else {
			if !existing.HasMarker && !opts.ExpectedOwned && !opts.Force {
				return SyncResult{}, ErrUnmanagedTarget
			}
			baseline := opts.ExpectedHash
			if baseline == "" && existing.HasMarker {
				baseline = existing.Marker.ContentHash
			}
			if baseline != "" && existing.CurrentHash != baseline && !opts.Force {
				return SyncResult{}, ErrTargetModified
			}
		}
	}

	parentDir := filepath.Dir(opts.TargetDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return SyncResult{}, fmt.Errorf("create target parent %s: %w", parentDir, err)
	}

	stageDir, err := os.MkdirTemp(parentDir, ".agyplug-stage-"+opts.PluginID+"-*")
	if err != nil {
		return SyncResult{}, fmt.Errorf("create staging directory: %w", err)
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if err := os.Chmod(stageDir, 0o755); err != nil {
		return SyncResult{}, err
	}

	if err := copyTree(opts.SourceDir, stageDir); err != nil {
		return SyncResult{}, err
	}

	contentHash, err := HashDir(stageDir)
	if err != nil {
		return SyncResult{}, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	marker := Marker{
		SchemaVersion: MarkerSchemaVersion,
		PluginID:      opts.PluginID,
		SourceType:    opts.SourceType,
		Source:        opts.Source,
		Ref:           opts.Ref,
		Subdir:        opts.Subdir,
		Commit:        opts.Commit,
		ContentHash:   contentHash,
		SyncedAt:      now,
	}
	markerBytes, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return SyncResult{}, err
	}
	markerBytes = append(markerBytes, '\n')
	if err := os.WriteFile(filepath.Join(stageDir, MarkerFile), markerBytes, 0o644); err != nil {
		return SyncResult{}, err
	}

	changed := !existing.Exists || !existing.IsDir || existing.CurrentHash != contentHash || (existing.HasMarker && existing.Marker.Commit != opts.Commit)

	if existing.Exists {
		backupDir, err := os.MkdirTemp(parentDir, ".agyplug-backup-"+opts.PluginID+"-*")
		if err != nil {
			return SyncResult{}, fmt.Errorf("create backup slot: %w", err)
		}
		if err := os.RemoveAll(backupDir); err != nil {
			return SyncResult{}, err
		}
		if err := os.Rename(opts.TargetDir, backupDir); err != nil {
			return SyncResult{}, fmt.Errorf("move existing target to backup: %w", err)
		}
		if err := os.Rename(stageDir, opts.TargetDir); err != nil {
			_ = os.Rename(backupDir, opts.TargetDir)
			return SyncResult{}, fmt.Errorf("swap staged plugin into %s: %w", opts.TargetDir, err)
		}
		cleanupStage = false
		_ = os.RemoveAll(backupDir)
	} else {
		if err := os.Rename(stageDir, opts.TargetDir); err != nil {
			return SyncResult{}, fmt.Errorf("move staged plugin to %s: %w", opts.TargetDir, err)
		}
		cleanupStage = false
	}

	return SyncResult{
		ContentHash: contentHash,
		Changed:     changed,
		SyncedAt:    now,
	}, nil
}

// RemoveTarget verifies ownership and removes targetDir, pruning empty workspace .agents/plugins and .agents dirs.
func RemoveTarget(targetDir, expectedHash string, expectedOwned, force bool) error {
	existing, err := InspectTarget(targetDir)
	if err != nil && !force {
		return err
	}
	if !existing.Exists {
		return nil
	}

	if !force {
		if !existing.IsDir {
			return ErrUnmanagedTarget
		}
		if !existing.HasMarker && !expectedOwned {
			return ErrUnmanagedTarget
		}
		baseline := expectedHash
		if baseline == "" && existing.HasMarker {
			baseline = existing.Marker.ContentHash
		}
		if baseline != "" && existing.CurrentHash != baseline {
			return ErrTargetModified
		}
	}

	if err := os.RemoveAll(targetDir); err != nil {
		return fmt.Errorf("remove %s: %w", targetDir, err)
	}

	pruneEmptyAgentsDirs(filepath.Dir(targetDir))
	return nil
}

func pruneEmptyAgentsDirs(pluginsDir string) {
	if filepath.Base(pluginsDir) != "plugins" {
		return
	}
	agentsDir := filepath.Dir(pluginsDir)
	if filepath.Base(agentsDir) != ".agents" {
		return
	}
	if entries, err := os.ReadDir(pluginsDir); err == nil && len(entries) == 0 {
		if err := os.Remove(pluginsDir); err == nil {
			if entries2, err := os.ReadDir(agentsDir); err == nil && len(entries2) == 0 {
				_ = os.Remove(agentsDir)
			}
		}
	}
}

func copyTree(srcRoot, dstRoot string) error {
	evalRoot, err := filepath.EvalSymlinks(srcRoot)
	if err != nil {
		return fmt.Errorf("resolve source root %s: %w", srcRoot, err)
	}

	return filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == srcRoot {
			return nil
		}
		if shouldSkipName(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dstRoot, rel)

		linfo, err := os.Lstat(p)
		if err != nil {
			return err
		}

		switch {
		case linfo.Mode()&os.ModeSymlink != 0:
			if err := validateInternalSymlink(srcRoot, evalRoot, p, rel); err != nil {
				return err
			}
			linkTarget, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(linkTarget, dstPath)

		case linfo.IsDir():
			mode := linfo.Mode().Perm() | 0o700
			return os.MkdirAll(dstPath, mode)

		default:
			return copyFile(p, dstPath, linfo.Mode().Perm())
		}
	})
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func validateInternalSymlink(root, evalRoot, absLink, relLink string) error {
	target, err := os.Readlink(absLink)
	if err != nil {
		return err
	}
	if filepath.IsAbs(target) {
		return fmt.Errorf("symlink %q points to absolute path %q outside plugin root", relLink, target)
	}
	resolvedRel := filepath.Clean(filepath.Join(filepath.Dir(relLink), target))
	if resolvedRel == ".." || strings.HasPrefix(resolvedRel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("symlink %q escapes plugin root (%q)", relLink, target)
	}
	if resolvedAbs, evalErr := filepath.EvalSymlinks(absLink); evalErr == nil {
		relFromEval, relErr := filepath.Rel(evalRoot, resolvedAbs)
		if relErr != nil || relFromEval == ".." || strings.HasPrefix(relFromEval, ".."+string(filepath.Separator)) {
			return fmt.Errorf("symlink %q resolves outside plugin root %s", relLink, root)
		}
	}
	return nil
}

func shouldSkipName(name string) bool {
	return name == ".git" || name == MarkerFile || name == ".DS_Store"
}
