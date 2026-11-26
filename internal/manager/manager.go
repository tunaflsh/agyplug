package manager

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tunaflsh/agyplug/internal/config"
	"github.com/tunaflsh/agyplug/internal/gitexclude"
	"github.com/tunaflsh/agyplug/internal/gitutil"
	"github.com/tunaflsh/agyplug/internal/manifest"
	"github.com/tunaflsh/agyplug/internal/source"
	"github.com/tunaflsh/agyplug/internal/state"
	"github.com/tunaflsh/agyplug/internal/syncer"
)

// Manager orchestrates plugin store operations, materialization, updates, and diagnostics.
type Manager struct {
	Paths config.Paths
	Store *state.Store
}

// New creates a Manager for the given Paths.
func New(paths config.Paths) *Manager {
	return &Manager{
		Paths: paths,
		Store: state.NewStore(paths),
	}
}

// AddOptions configures adding a plugin to the agyplug store.
type AddOptions struct {
	Source       string
	ID           string
	Ref          string
	Subdir       string
	AttachGlobal bool
	AttachWS     bool
	Workspace    string
	UseCWD       bool
	NoExclude    bool
	Force        bool
}

// AddResult describes a newly added plugin and any immediate attachments.
type AddResult struct {
	Record      state.PluginRecord  `json:"plugin"`
	Components  manifest.Components `json:"components"`
	Attachments []AttachResult      `json:"attachments,omitempty"`
}

// AttachOptions configures attaching a stored plugin to global or workspace scope.
type AttachOptions struct {
	PluginID  string
	Global    bool
	Workspace string
	UseCWD    bool
	NoExclude bool
	Force     bool
}

// AttachResult describes the outcome of attaching a plugin.
type AttachResult struct {
	PluginID    string   `json:"pluginId"`
	Scope       string   `json:"scope"`
	Workspace   string   `json:"workspace,omitempty"`
	TargetPath  string   `json:"targetPath"`
	GitExcluded bool     `json:"gitExcluded,omitempty"`
	Changed     bool     `json:"changed"`
	Commit      string   `json:"commit,omitempty"`
	ContentHash string   `json:"contentHash"`
	Warnings    []string `json:"warnings,omitempty"`
}

// DetachOptions configures detaching a plugin from one or all targets.
type DetachOptions struct {
	PluginID  string
	Global    bool
	Workspace string
	UseCWD    bool
	All       bool
	Force     bool
}

// DetachResult describes detached targets.
type DetachResult struct {
	PluginID string   `json:"pluginId"`
	Removed  []string `json:"removed"`
}

// UpdateOptions configures updating stored plugins and re-syncing attachments.
type UpdateOptions struct {
	PluginIDs []string
	CheckOnly bool
	NoSync    bool
	Force     bool
}

// AttachmentSyncOutcome reports the sync result for one attachment.
type AttachmentSyncOutcome struct {
	Scope      string `json:"scope"`
	Workspace  string `json:"workspace,omitempty"`
	TargetPath string `json:"targetPath"`
	Status     string `json:"status"` // synced, unchanged, outdated, modified, missing-workspace, missing-target, error
	Error      string `json:"error,omitempty"`
}

// UpdateResult reports the outcome of updating one plugin.
type UpdateResult struct {
	PluginID        string                  `json:"pluginId"`
	SourceType      string                  `json:"sourceType"`
	OldCommit       string                  `json:"oldCommit,omitempty"`
	NewCommit       string                  `json:"newCommit,omitempty"`
	UpdateAvailable bool                    `json:"updateAvailable"`
	Updated         bool                    `json:"updated"`
	Commits         []gitutil.CommitInfo    `json:"commits,omitempty"`
	TotalCommits    int                     `json:"totalCommits,omitempty"`
	SyncResults     []AttachmentSyncOutcome `json:"syncResults,omitempty"`
	Error           string                  `json:"error,omitempty"`
}

// SyncOptions configures re-syncing materialized attachments without fetching remotes.
type SyncOptions struct {
	PluginIDs []string
	Global    bool
	Workspace string
	UseCWD    bool
	Force     bool
}

// SyncTargetResult reports the outcome of syncing one attachment.
type SyncTargetResult struct {
	PluginID   string `json:"pluginId"`
	Scope      string `json:"scope"`
	Workspace  string `json:"workspace,omitempty"`
	TargetPath string `json:"targetPath"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
}

// ListOptions configures listing stored plugins.
type ListOptions struct {
	Workspace string
	UseCWD    bool
}

// ListEntry summarizes a stored plugin.
type ListEntry struct {
	ID              string `json:"id"`
	ManifestName    string `json:"manifestName,omitempty"`
	Version         string `json:"version,omitempty"`
	SourceType      string `json:"sourceType"`
	Source          string `json:"source"`
	Ref             string `json:"ref,omitempty"`
	Subdir          string `json:"subdir,omitempty"`
	Commit          string `json:"commit,omitempty"`
	AttachmentCount int    `json:"attachmentCount"`
	AttachedGlobal  bool   `json:"attachedGlobal"`
	AttachedCurrent bool   `json:"attachedCurrent"`
}

// StatusOptions configures detailed plugin status inspection.
type StatusOptions struct {
	PluginIDs []string
}

// AttachmentStatus describes live filesystem vs recorded state for one attachment.
type AttachmentStatus struct {
	Scope        string    `json:"scope"`
	Workspace    string    `json:"workspace,omitempty"`
	TargetPath   string    `json:"targetPath"`
	GitExcluded  bool      `json:"gitExcluded,omitempty"`
	SyncedCommit string    `json:"syncedCommit,omitempty"`
	SyncedHash   string    `json:"syncedHash,omitempty"`
	SyncedAt     time.Time `json:"syncedAt"`
	State        string    `json:"state"` // in-sync, outdated, modified, missing-target, missing-workspace
}

// StatusEntry provides detailed store and attachment diagnostics for one plugin.
type StatusEntry struct {
	Record      state.PluginRecord   `json:"plugin"`
	StorePath   string               `json:"storePath"`
	Components  manifest.Components  `json:"components"`
	DirtyStore  bool                 `json:"dirtyStore,omitempty"`
	Attachments []AttachmentStatus   `json:"attachments,omitempty"`
}

// RemoveOptions configures removing a plugin from the agyplug store.
type RemoveOptions struct {
	PluginID    string
	Force       bool
	KeepTargets bool
}

// RemoveResult reports what was removed.
type RemoveResult struct {
	PluginID        string   `json:"pluginId"`
	DetachedTargets []string `json:"detachedTargets,omitempty"`
	DeletedStore    bool     `json:"deletedStore"`
}

// ValidateResult holds combined built-in and `agy plugin validate` findings.
type ValidateResult struct {
	Target   string              `json:"target"`
	Dir      string              `json:"dir"`
	AgyUsed  bool                `json:"agyUsed"`
	Valid    bool                `json:"valid"`
	Findings []manifest.Finding  `json:"findings"`
	AgyRaw   json.RawMessage     `json:"agyReport,omitempty"`
}

// DoctorOptions configures store and attachment health checks.
type DoctorOptions struct {
	Workspace string
	UseCWD    bool
	Prune     bool
}

// DoctorIssue describes a single problem or warning found by Doctor.
type DoctorIssue struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"` // error, warning
	PluginID string `json:"pluginId,omitempty"`
	Path     string `json:"path,omitempty"`
	Message  string `json:"message"`
}

// DoctorResult summarizes all findings and pruned entries.
type DoctorResult struct {
	Healthy bool          `json:"healthy"`
	Issues  []DoctorIssue `json:"issues"`
	Pruned  []string      `json:"pruned,omitempty"`
}

// Add clones (or registers) a plugin in the store and optionally attaches it.
func (m *Manager) Add(opts AddOptions) (AddResult, error) {
	spec, err := source.Parse(opts.Source, opts.Ref, opts.Subdir)
	if err != nil {
		return AddResult{}, err
	}

	if opts.ID != "" {
		if err := source.ValidateID(opts.ID); err != nil {
			return AddResult{}, err
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	var rec state.PluginRecord
	var comps manifest.Components

	if spec.Type == source.TypeGit {
		if err := os.MkdirAll(m.Paths.StoreDir, 0o755); err != nil {
			return AddResult{}, fmt.Errorf("create store directory: %w", err)
		}
		tempClone, err := os.MkdirTemp(m.Paths.StoreDir, ".tmp-clone-*")
		if err != nil {
			return AddResult{}, fmt.Errorf("create temp clone directory: %w", err)
		}
		cleanupTemp := true
		defer func() {
			if cleanupTemp {
				_ = os.RemoveAll(tempClone)
			}
		}()

		if err := gitutil.Clone(spec.URL, tempClone, spec.Ref); err != nil {
			return AddResult{}, err
		}

		pluginRoot := tempClone
		if spec.Subdir != "" {
			pluginRoot = filepath.Join(tempClone, filepath.FromSlash(spec.Subdir))
		}
		man, loadedComps, err := manifest.Load(pluginRoot)
		if err != nil {
			return AddResult{}, fmt.Errorf("invalid plugin in %s: %w", opts.Source, err)
		}
		comps = loadedComps

		id := resolvePluginID(opts.ID, man.Name, spec.DefaultID)
		if err := source.ValidateID(id); err != nil {
			return AddResult{}, err
		}

		commit, err := gitutil.HeadCommit(tempClone)
		if err != nil {
			return AddResult{}, err
		}

		destDir := filepath.Join(m.Paths.StoreDir, id)
		err = m.Store.WithLock(func(st *state.State) (bool, error) {
			var existingAttachments []state.Attachment
			var addedAt time.Time
			if existing, ok := st.Plugins[id]; ok {
				if !opts.Force {
					return false, fmt.Errorf("plugin %q already exists in store (use --force to replace or `agyplug update %s`)", id, id)
				}
				existingAttachments = existing.Attachments
				addedAt = existing.AddedAt
			} else if _, statErr := os.Lstat(destDir); statErr == nil && !opts.Force {
				return false, fmt.Errorf("store directory %s already exists (use --force to replace)", destDir)
			}

			if _, statErr := os.Lstat(destDir); statErr == nil {
				if err := os.RemoveAll(destDir); err != nil {
					return false, fmt.Errorf("remove existing store dir %s: %w", destDir, err)
				}
			}
			if err := os.Rename(tempClone, destDir); err != nil {
				return false, fmt.Errorf("move cloned plugin to %s: %w", destDir, err)
			}
			cleanupTemp = false

			if addedAt.IsZero() {
				addedAt = now
			}
			rec = state.PluginRecord{
				ID:           id,
				SourceType:   source.TypeGit,
				URL:          spec.URL,
				Subdir:       spec.Subdir,
				Ref:          spec.Ref,
				Commit:       commit,
				ManifestName: man.EffectiveName(id),
				Version:      man.Version,
				Description:  man.Description,
				AddedAt:      addedAt,
				UpdatedAt:    now,
				Attachments:  existingAttachments,
			}
			st.Plugins[id] = &rec
			return true, nil
		})
		if err != nil {
			return AddResult{}, err
		}
	} else {
		pluginRoot := spec.LocalPath
		if spec.Subdir != "" {
			pluginRoot = filepath.Join(spec.LocalPath, filepath.FromSlash(spec.Subdir))
		}
		man, loadedComps, err := manifest.Load(pluginRoot)
		if err != nil {
			return AddResult{}, fmt.Errorf("invalid plugin in %s: %w", pluginRoot, err)
		}
		comps = loadedComps

		id := resolvePluginID(opts.ID, man.Name, spec.DefaultID)
		if err := source.ValidateID(id); err != nil {
			return AddResult{}, err
		}

		err = m.Store.WithLock(func(st *state.State) (bool, error) {
			var existingAttachments []state.Attachment
			var addedAt time.Time
			if existing, ok := st.Plugins[id]; ok {
				if !opts.Force {
					return false, fmt.Errorf("plugin %q already exists in store (use --force to replace)", id)
				}
				existingAttachments = existing.Attachments
				addedAt = existing.AddedAt
			}
			if addedAt.IsZero() {
				addedAt = now
			}
			rec = state.PluginRecord{
				ID:           id,
				SourceType:   source.TypeLocal,
				LocalPath:    spec.LocalPath,
				Subdir:       spec.Subdir,
				ManifestName: man.EffectiveName(id),
				Version:      man.Version,
				Description:  man.Description,
				AddedAt:      addedAt,
				UpdatedAt:    now,
				Attachments:  existingAttachments,
			}
			st.Plugins[id] = &rec
			return true, nil
		})
		if err != nil {
			return AddResult{}, err
		}
	}

	out := AddResult{
		Record:     rec,
		Components: comps,
	}

	if opts.AttachGlobal {
		ar, err := m.Attach(AttachOptions{
			PluginID: rec.ID,
			Global:   true,
			Force:    opts.Force,
		})
		if err != nil {
			return out, err
		}
		out.Attachments = append(out.Attachments, ar)
	}
	if opts.AttachWS {
		ar, err := m.Attach(AttachOptions{
			PluginID:  rec.ID,
			Workspace: opts.Workspace,
			UseCWD:    opts.UseCWD,
			NoExclude: opts.NoExclude,
			Force:     opts.Force,
		})
		if err != nil {
			return out, err
		}
		out.Attachments = append(out.Attachments, ar)
	}

	// Reload record if attachments were added.
	if len(out.Attachments) > 0 {
		if st, loadErr := m.Store.Load(); loadErr == nil {
			if updated, ok := st.Plugins[rec.ID]; ok {
				out.Record = *updated
			}
		}
	}

	return out, nil
}

// Attach materializes a stored plugin into global or workspace plugin directory.
func (m *Manager) Attach(opts AttachOptions) (AttachResult, error) {
	if err := source.ValidateID(opts.PluginID); err != nil {
		return AttachResult{}, err
	}

	var scope, wsRoot, gitTop, targetPath string
	if opts.Global {
		scope = "global"
		targetPath = filepath.Join(m.Paths.GlobalPluginsDir, opts.PluginID)
	} else {
		var err error
		wsRoot, gitTop, err = config.ResolveWorkspaceRoot(opts.Workspace, opts.UseCWD)
		if err != nil {
			return AttachResult{}, err
		}
		scope = "workspace"
		targetPath = filepath.Join(wsRoot, ".agents", "plugins", opts.PluginID)
	}

	var res AttachResult
	err := m.Store.WithLock(func(st *state.State) (bool, error) {
		rec, ok := st.Plugins[opts.PluginID]
		if !ok {
			return false, fmt.Errorf("plugin %q is not in agyplug store (run `agyplug add` first)", opts.PluginID)
		}

		srcDir := m.sourceDirFor(rec)
		man, _, err := manifest.Load(srcDir)
		if err != nil {
			return false, fmt.Errorf("load plugin %q from %s: %w", rec.ID, srcDir, err)
		}
		manifestName := man.EffectiveName(rec.ID)

		warnings := detectNameCollisions(filepath.Dir(targetPath), rec.ID, manifestName)

		var expectedHash string
		var expectedOwned bool
		existingIdx := -1
		for i, a := range rec.Attachments {
			if a.TargetPath == targetPath {
				existingIdx = i
				expectedHash = a.SyncedHash
				expectedOwned = true
				break
			}
		}

		syncRes, err := syncer.Sync(syncer.SyncOptions{
			PluginID:      rec.ID,
			SourceType:    rec.SourceType,
			Source:        displaySource(rec),
			Ref:           rec.Ref,
			Subdir:        rec.Subdir,
			Commit:        rec.Commit,
			SourceDir:     srcDir,
			TargetDir:     targetPath,
			ExpectedHash:  expectedHash,
			ExpectedOwned: expectedOwned,
			Force:         opts.Force,
		})
		if err != nil {
			return false, err
		}

		gitExcluded := false
		if scope == "workspace" && gitTop != "" && !opts.NoExclude {
			if excludeErr := m.addGitExclude(gitTop, targetPath); excludeErr != nil {
				warnings = append(warnings, fmt.Sprintf("could not update git info/exclude: %v", excludeErr))
			} else {
				gitExcluded = true
			}
		}

		att := state.Attachment{
			Scope:        scope,
			Workspace:    wsRoot,
			TargetPath:   targetPath,
			GitExcluded:  gitExcluded,
			SyncedCommit: rec.Commit,
			SyncedHash:   syncRes.ContentHash,
			SyncedAt:     syncRes.SyncedAt,
		}
		if existingIdx >= 0 {
			rec.Attachments[existingIdx] = att
		} else {
			rec.Attachments = append(rec.Attachments, att)
		}
		rec.ManifestName = manifestName
		rec.Version = man.Version
		rec.Description = man.Description

		res = AttachResult{
			PluginID:    rec.ID,
			Scope:       scope,
			Workspace:   wsRoot,
			TargetPath:  targetPath,
			GitExcluded: gitExcluded,
			Changed:     syncRes.Changed,
			Commit:      rec.Commit,
			ContentHash: syncRes.ContentHash,
			Warnings:    warnings,
		}
		return true, nil
	})
	return res, err
}

// Detach removes materialized plugin target(s) and updates state and .git/info/exclude.
func (m *Manager) Detach(opts DetachOptions) (DetachResult, error) {
	if err := source.ValidateID(opts.PluginID); err != nil {
		return DetachResult{}, err
	}

	var targetPath string
	if !opts.All {
		if opts.Global {
			targetPath = filepath.Join(m.Paths.GlobalPluginsDir, opts.PluginID)
		} else if opts.Workspace != "" {
			abs, err := filepath.Abs(opts.Workspace)
			if err != nil {
				return DetachResult{}, err
			}
			targetPath = filepath.Join(filepath.Clean(abs), ".agents", "plugins", opts.PluginID)
		} else {
			wsRoot, _, err := config.ResolveWorkspaceRoot("", opts.UseCWD)
			if err != nil {
				return DetachResult{}, err
			}
			targetPath = filepath.Join(wsRoot, ".agents", "plugins", opts.PluginID)
		}
	}

	var removed []string
	err := m.Store.WithLock(func(st *state.State) (bool, error) {
		rec, ok := st.Plugins[opts.PluginID]
		if !ok {
			return false, fmt.Errorf("plugin %q is not in agyplug store", opts.PluginID)
		}

		var remaining []state.Attachment
		matched := false
		for _, a := range rec.Attachments {
			if !opts.All && a.TargetPath != targetPath {
				remaining = append(remaining, a)
				continue
			}
			matched = true
			if err := syncer.RemoveTarget(a.TargetPath, a.SyncedHash, true, opts.Force); err != nil {
				return false, err
			}
			if a.Scope == "workspace" && a.GitExcluded && a.Workspace != "" {
				if top, topErr := gitutil.TopLevel(a.Workspace); topErr == nil && top != "" {
					_ = m.removeGitExclude(top, a.TargetPath)
				}
			}
			removed = append(removed, a.TargetPath)
		}

		if !opts.All && !matched {
			// Check if target directory exists with our marker anyway.
			info, inspectErr := syncer.InspectTarget(targetPath)
			if inspectErr == nil && info.Exists && info.HasMarker && info.Marker.PluginID == opts.PluginID {
				if err := syncer.RemoveTarget(targetPath, info.Marker.ContentHash, true, opts.Force); err != nil {
					return false, err
				}
				if !opts.Global {
					wsDir := filepath.Dir(filepath.Dir(filepath.Dir(targetPath)))
					if top, topErr := gitutil.TopLevel(wsDir); topErr == nil && top != "" {
						_ = m.removeGitExclude(top, targetPath)
					}
				}
				removed = append(removed, targetPath)
				return false, nil
			}
			return false, fmt.Errorf("plugin %q is not attached at %s", opts.PluginID, targetPath)
		}

		rec.Attachments = remaining
		return true, nil
	})
	return DetachResult{PluginID: opts.PluginID, Removed: removed}, err
}

// Update fetches updates for stored plugins and re-syncs all active attachments unless disabled.
func (m *Manager) Update(opts UpdateOptions) ([]UpdateResult, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}

	ids, err := selectPluginIDs(st, opts.PluginIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	var results []UpdateResult
	for _, id := range ids {
		rec := st.Plugins[id]
		res := m.updateOne(rec, opts)
		results = append(results, res)
	}
	return results, nil
}

func (m *Manager) updateOne(initial *state.PluginRecord, opts UpdateOptions) UpdateResult {
	res := UpdateResult{
		PluginID:   initial.ID,
		SourceType: initial.SourceType,
		OldCommit:  initial.Commit,
	}

	if initial.SourceType == source.TypeGit {
		storeDir := filepath.Join(m.Paths.StoreDir, initial.ID)
		if _, err := os.Stat(storeDir); err != nil {
			res.Error = fmt.Sprintf("missing store directory %s: %v", storeDir, err)
			return res
		}

		dirty, err := gitutil.IsDirty(storeDir)
		if err != nil {
			res.Error = err.Error()
			return res
		}
		if dirty && !opts.Force {
			res.Error = fmt.Sprintf("store checkout %s has uncommitted modifications (use --force to reset)", storeDir)
			return res
		}

		if err := gitutil.Fetch(storeDir); err != nil {
			res.Error = err.Error()
			return res
		}

		targetRef, targetSHA, isBranch, err := gitutil.ResolveTarget(storeDir, initial.Ref)
		if err != nil {
			res.Error = err.Error()
			return res
		}
		res.NewCommit = targetSHA
		res.UpdateAvailable = initial.Commit != targetSHA

		if commits, total, cErr := gitutil.CommitsBetween(storeDir, initial.Commit, targetSHA, 5); cErr == nil {
			res.Commits = commits
			res.TotalCommits = total
		}

		if opts.CheckOnly {
			for _, a := range initial.Attachments {
				res.SyncResults = append(res.SyncResults, inspectAttachmentSyncStatus(m.sourceDirFor(initial), initial.Commit, a))
			}
			return res
		}

		if initial.Commit != targetSHA || opts.Force {
			if err := gitutil.UpdateTo(storeDir, targetRef, targetSHA, isBranch, opts.Force); err != nil {
				res.Error = err.Error()
				return res
			}
			res.Updated = initial.Commit != targetSHA
		}
	} else {
		srcDir := m.sourceDirFor(initial)
		if _, err := os.Stat(srcDir); err != nil {
			res.Error = fmt.Sprintf("missing local source %s: %v", srcDir, err)
			return res
		}
		if opts.CheckOnly {
			for _, a := range initial.Attachments {
				res.SyncResults = append(res.SyncResults, inspectAttachmentSyncStatus(srcDir, "", a))
			}
			return res
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	lockErr := m.Store.WithLock(func(st *state.State) (bool, error) {
		rec, ok := st.Plugins[initial.ID]
		if !ok {
			return false, fmt.Errorf("plugin %q removed during update", initial.ID)
		}

		srcDir := m.sourceDirFor(rec)
		if rec.SourceType == source.TypeGit {
			if head, headErr := gitutil.HeadCommit(filepath.Join(m.Paths.StoreDir, rec.ID)); headErr == nil {
				rec.Commit = head
				res.NewCommit = head
			}
		}
		if man, _, manErr := manifest.Load(srcDir); manErr == nil {
			rec.ManifestName = man.EffectiveName(rec.ID)
			rec.Version = man.Version
			rec.Description = man.Description
		}
		rec.UpdatedAt = now

		if !opts.NoSync {
			for i := range rec.Attachments {
				outcome := syncAttachment(rec, &rec.Attachments[i], srcDir, opts.Force)
				res.SyncResults = append(res.SyncResults, outcome)
			}
		}
		return true, nil
	})
	if lockErr != nil && res.Error == "" {
		res.Error = lockErr.Error()
	}
	return res
}

// Sync re-materializes attachments from the local store/source without touching git remotes.
func (m *Manager) Sync(opts SyncOptions) ([]SyncTargetResult, error) {
	var scopeFilter string
	var targetWS string
	if opts.Global {
		scopeFilter = "global"
	} else if opts.Workspace != "" || opts.UseCWD {
		wsRoot, _, err := config.ResolveWorkspaceRoot(opts.Workspace, opts.UseCWD)
		if err != nil {
			return nil, err
		}
		scopeFilter = "workspace"
		targetWS = wsRoot
	}

	var results []SyncTargetResult
	err := m.Store.WithLock(func(st *state.State) (bool, error) {
		ids, err := selectPluginIDs(st, opts.PluginIDs)
		if err != nil {
			return false, err
		}
		dirty := false
		for _, id := range ids {
			rec := st.Plugins[id]
			srcDir := m.sourceDirFor(rec)
			if _, statErr := os.Stat(srcDir); statErr != nil {
				for _, a := range rec.Attachments {
					if !matchesAttachmentFilter(a, scopeFilter, targetWS) {
						continue
					}
					results = append(results, SyncTargetResult{
						PluginID:   rec.ID,
						Scope:      a.Scope,
						Workspace:  a.Workspace,
						TargetPath: a.TargetPath,
						Status:     "error",
						Error:      fmt.Sprintf("missing source directory %s: %v", srcDir, statErr),
					})
				}
				continue
			}

			if man, _, manErr := manifest.Load(srcDir); manErr == nil {
				rec.ManifestName = man.EffectiveName(rec.ID)
				rec.Version = man.Version
				rec.Description = man.Description
			}

			for i := range rec.Attachments {
				a := &rec.Attachments[i]
				if !matchesAttachmentFilter(*a, scopeFilter, targetWS) {
					continue
				}
				outcome := syncAttachment(rec, a, srcDir, opts.Force)
				if outcome.Status == "synced" {
					dirty = true
				}
				results = append(results, SyncTargetResult{
					PluginID:   rec.ID,
					Scope:      outcome.Scope,
					Workspace:  outcome.Workspace,
					TargetPath: outcome.TargetPath,
					Status:     outcome.Status,
					Error:      outcome.Error,
				})
			}
		}
		return dirty, nil
	})
	return results, err
}

// List returns summary entries for all stored plugins.
func (m *Manager) List(opts ListOptions) ([]ListEntry, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}

	var currentWS string
	if ws, _, wsErr := config.ResolveWorkspaceRoot(opts.Workspace, opts.UseCWD); wsErr == nil {
		currentWS = ws
	}

	ids := sortedIDs(st)
	entries := make([]ListEntry, 0, len(ids))
	for _, id := range ids {
		rec := st.Plugins[id]
		entry := ListEntry{
			ID:              rec.ID,
			ManifestName:    rec.ManifestName,
			Version:         rec.Version,
			SourceType:      rec.SourceType,
			Source:          displaySource(rec),
			Ref:             rec.Ref,
			Subdir:          rec.Subdir,
			Commit:          rec.Commit,
			AttachmentCount: len(rec.Attachments),
		}
		for _, a := range rec.Attachments {
			if a.Scope == "global" {
				entry.AttachedGlobal = true
			} else if currentWS != "" && a.Workspace == currentWS {
				entry.AttachedCurrent = true
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// Status returns detailed inspection of stored plugins and live attachment states.
func (m *Manager) Status(opts StatusOptions) ([]StatusEntry, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}

	ids, err := selectPluginIDs(st, opts.PluginIDs)
	if err != nil {
		return nil, err
	}

	out := make([]StatusEntry, 0, len(ids))
	for _, id := range ids {
		rec := st.Plugins[id]
		srcDir := m.sourceDirFor(rec)
		_, comps, _ := manifest.Load(srcDir)

		var dirtyStore bool
		if rec.SourceType == source.TypeGit {
			if dirty, dErr := gitutil.IsDirty(filepath.Join(m.Paths.StoreDir, rec.ID)); dErr == nil {
				dirtyStore = dirty
			}
		}

		var srcHash string
		if h, hErr := syncer.HashDir(srcDir); hErr == nil {
			srcHash = h
		}

		atts := make([]AttachmentStatus, 0, len(rec.Attachments))
		for _, a := range rec.Attachments {
			atts = append(atts, AttachmentStatus{
				Scope:        a.Scope,
				Workspace:    a.Workspace,
				TargetPath:   a.TargetPath,
				GitExcluded:  a.GitExcluded,
				SyncedCommit: a.SyncedCommit,
				SyncedHash:   a.SyncedHash,
				SyncedAt:     a.SyncedAt,
				State:        evaluateAttachmentState(a, rec.Commit, srcHash),
			})
		}

		out = append(out, StatusEntry{
			Record:      *rec,
			StorePath:   srcDir,
			Components:  comps,
			DirtyStore:  dirtyStore,
			Attachments: atts,
		})
	}
	return out, nil
}

// Remove deletes a plugin from the agyplug store (and its cloned git directory, never local source dirs).
func (m *Manager) Remove(opts RemoveOptions) (RemoveResult, error) {
	if err := source.ValidateID(opts.PluginID); err != nil {
		return RemoveResult{}, err
	}

	var res RemoveResult
	res.PluginID = opts.PluginID

	err := m.Store.WithLock(func(st *state.State) (bool, error) {
		rec, ok := st.Plugins[opts.PluginID]
		if !ok {
			return false, fmt.Errorf("plugin %q is not in agyplug store", opts.PluginID)
		}

		if len(rec.Attachments) > 0 && !opts.Force {
			return false, fmt.Errorf("plugin %q still has %d attachment(s); detach first or pass --force", opts.PluginID, len(rec.Attachments))
		}

		if !opts.KeepTargets {
			for _, a := range rec.Attachments {
				if err := syncer.RemoveTarget(a.TargetPath, a.SyncedHash, true, opts.Force); err != nil {
					return false, err
				}
				if a.Scope == "workspace" && a.GitExcluded && a.Workspace != "" {
					if top, topErr := gitutil.TopLevel(a.Workspace); topErr == nil && top != "" {
						_ = m.removeGitExclude(top, a.TargetPath)
					}
				}
				res.DetachedTargets = append(res.DetachedTargets, a.TargetPath)
			}
		}

		if rec.SourceType == source.TypeGit {
			storeDir := filepath.Join(m.Paths.StoreDir, rec.ID)
			if _, statErr := os.Lstat(storeDir); statErr == nil {
				if err := os.RemoveAll(storeDir); err != nil {
					return false, fmt.Errorf("remove store dir %s: %w", storeDir, err)
				}
				res.DeletedStore = true
			}
		}

		delete(st.Plugins, opts.PluginID)
		return true, nil
	})
	return res, err
}

// Validate runs built-in checks and `agy plugin validate` (when `agy` is available) on a stored ID or path.
func (m *Manager) Validate(target string, strict bool) (ValidateResult, error) {
	if target == "" {
		target = "."
	}

	dir := target
	if st, err := m.Store.Load(); err == nil {
		if rec, ok := st.Plugins[target]; ok {
			dir = m.sourceDirFor(rec)
		}
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return ValidateResult{}, err
	}
	absDir = filepath.Clean(absDir)
	info, err := os.Stat(absDir)
	if err != nil {
		return ValidateResult{}, fmt.Errorf("validate %q: %w", absDir, err)
	}
	if !info.IsDir() {
		return ValidateResult{}, fmt.Errorf("validate %q is not a directory", absDir)
	}

	findings := manifest.ValidateBuiltin(absDir)
	res := ValidateResult{
		Target:   target,
		Dir:      absDir,
		Findings: findings,
		Valid:    !hasValidationFailure(findings, strict),
	}

	if agyBin, lookErr := exec.LookPath("agy"); lookErr == nil {
		args := []string{"plugin", "validate", "--json"}
		if strict {
			args = append(args, "--strict")
		}
		args = append(args, absDir)

		cmd := exec.Command(agyBin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()

		res.AgyUsed = true
		rawOut := bytes.TrimSpace(stdout.Bytes())
		if len(rawOut) > 0 && json.Valid(rawOut) {
			res.AgyRaw = append(json.RawMessage(nil), rawOut...)
			var report struct {
				Findings []manifest.Finding `json:"findings"`
			}
			if unmarshalErr := json.Unmarshal(rawOut, &report); unmarshalErr == nil {
				res.Findings = mergeFindings(res.Findings, report.Findings)
			}
		} else if runErr != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = runErr.Error()
			}
			res.Findings = append(res.Findings, manifest.Finding{
				Severity: "error",
				File:     "agy",
				Message:  msg,
			})
		}
		res.Valid = runErr == nil && !hasValidationFailure(res.Findings, strict)
	}

	return res, nil
}

// Doctor audits store integrity, attachment drift, orphaned targets, and duplicate manifest names.
func (m *Manager) Doctor(opts DoctorOptions) (DoctorResult, error) {
	var res DoctorResult

	var currentWS string
	if ws, _, wsErr := config.ResolveWorkspaceRoot(opts.Workspace, opts.UseCWD); wsErr == nil {
		currentWS = ws
	}

	err := m.Store.WithLock(func(st *state.State) (bool, error) {
		dirty := false

		// 1. Check store dirs on disk vs state.
		if entries, readErr := os.ReadDir(m.Paths.StoreDir); readErr == nil {
			for _, e := range entries {
				if !e.IsDir() || strings.HasPrefix(e.Name(), ".tmp-") {
					continue
				}
				if _, ok := st.Plugins[e.Name()]; !ok {
					res.Issues = append(res.Issues, DoctorIssue{
						Kind:     "untracked-store-dir",
						Severity: "warning",
						PluginID: e.Name(),
						Path:     filepath.Join(m.Paths.StoreDir, e.Name()),
						Message:  "directory exists in store but is not recorded in state.json",
					})
				}
			}
		}

		// 2. Check each plugin record and its attachments.
		for _, id := range sortedIDs(st) {
			rec := st.Plugins[id]
			srcDir := m.sourceDirFor(rec)
			if _, statErr := os.Stat(srcDir); statErr != nil {
				res.Issues = append(res.Issues, DoctorIssue{
					Kind:     "missing-source",
					Severity: "error",
					PluginID: id,
					Path:     srcDir,
					Message:  fmt.Sprintf("plugin source directory missing: %v", statErr),
				})
			}

			var srcHash string
			if h, hErr := syncer.HashDir(srcDir); hErr == nil {
				srcHash = h
			}

			var kept []state.Attachment
			for _, a := range rec.Attachments {
				attState := evaluateAttachmentState(a, rec.Commit, srcHash)
				switch attState {
				case "missing-workspace":
					if opts.Prune {
						res.Pruned = append(res.Pruned, a.TargetPath)
						dirty = true
						continue
					}
					res.Issues = append(res.Issues, DoctorIssue{
						Kind:     "missing-workspace",
						Severity: "warning",
						PluginID: id,
						Path:     a.TargetPath,
						Message:  fmt.Sprintf("attached workspace %s no longer exists (run `agyplug doctor --prune` to clean up)", a.Workspace),
					})
				case "missing-target":
					if opts.Prune {
						if a.Scope == "workspace" && a.GitExcluded && a.Workspace != "" {
							if top, topErr := gitutil.TopLevel(a.Workspace); topErr == nil && top != "" {
								_ = m.removeGitExclude(top, a.TargetPath)
							}
						}
						res.Pruned = append(res.Pruned, a.TargetPath)
						dirty = true
						continue
					}
					res.Issues = append(res.Issues, DoctorIssue{
						Kind:     "missing-target",
						Severity: "warning",
						PluginID: id,
						Path:     a.TargetPath,
						Message:  "attached target directory is missing (run `agyplug sync` or `agyplug doctor --prune`)",
					})
				case "modified":
					res.Issues = append(res.Issues, DoctorIssue{
						Kind:     "target-modified",
						Severity: "warning",
						PluginID: id,
						Path:     a.TargetPath,
						Message:  "target directory has local modifications that differ from synced hash",
					})
				case "outdated":
					res.Issues = append(res.Issues, DoctorIssue{
						Kind:     "target-outdated",
						Severity: "warning",
						PluginID: id,
						Path:     a.TargetPath,
						Message:  "target directory is behind the current store revision (run `agyplug sync`)",
					})
				}
				kept = append(kept, a)
			}
			if opts.Prune && len(kept) != len(rec.Attachments) {
				rec.Attachments = kept
			}
		}

		// 3. Scan global and current workspace plugin dirs for orphaned agyplug markers and name collisions.
		scanDirs := []string{m.Paths.GlobalPluginsDir}
		if currentWS != "" {
			scanDirs = append(scanDirs, filepath.Join(currentWS, ".agents", "plugins"))
		}
		for _, parent := range scanDirs {
			res.Issues = append(res.Issues, auditPluginsDir(st, parent)...)
		}

		return dirty, nil
	})
	if err != nil {
		return DoctorResult{}, err
	}

	res.Healthy = len(res.Issues) == 0
	return res, nil
}

func (m *Manager) sourceDirFor(rec *state.PluginRecord) string {
	base := rec.LocalPath
	if rec.SourceType == source.TypeGit {
		base = filepath.Join(m.Paths.StoreDir, rec.ID)
	}
	if rec.Subdir != "" {
		return filepath.Join(base, filepath.FromSlash(rec.Subdir))
	}
	return base
}

func (m *Manager) addGitExclude(gitTop, targetPath string) error {
	rel, err := filepath.Rel(gitTop, targetPath)
	if err != nil {
		return err
	}
	slash := filepath.ToSlash(rel)
	if slash == ".." || strings.HasPrefix(slash, "../") {
		return fmt.Errorf("target %s is outside git repo %s", targetPath, gitTop)
	}
	excludeFile, err := gitutil.ExcludeFile(gitTop)
	if err != nil {
		return err
	}
	return gitexclude.Add(excludeFile, "/"+strings.TrimSuffix(slash, "/")+"/")
}

func (m *Manager) removeGitExclude(gitTop, targetPath string) error {
	rel, err := filepath.Rel(gitTop, targetPath)
	if err != nil {
		return err
	}
	slash := filepath.ToSlash(rel)
	if slash == ".." || strings.HasPrefix(slash, "../") {
		return nil
	}
	excludeFile, err := gitutil.ExcludeFile(gitTop)
	if err != nil {
		return err
	}
	return gitexclude.Remove(excludeFile, "/"+strings.TrimSuffix(slash, "/")+"/")
}

func resolvePluginID(explicitID, manifestName, fallbackID string) string {
	if explicitID != "" {
		return explicitID
	}
	if manifestName != "" {
		return source.SanitizeID(manifestName)
	}
	return fallbackID
}

func displaySource(rec *state.PluginRecord) string {
	if rec.SourceType == source.TypeGit {
		return rec.URL
	}
	return rec.LocalPath
}

func selectPluginIDs(st *state.State, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return sortedIDs(st), nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, id := range requested {
		if _, ok := st.Plugins[id]; !ok {
			return nil, fmt.Errorf("plugin %q is not in agyplug store", id)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func sortedIDs(st *state.State) []string {
	ids := make([]string, 0, len(st.Plugins))
	for id := range st.Plugins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func matchesAttachmentFilter(a state.Attachment, scopeFilter, targetWS string) bool {
	if scopeFilter == "" {
		return true
	}
	if a.Scope != scopeFilter {
		return false
	}
	if scopeFilter == "workspace" && targetWS != "" && a.Workspace != targetWS {
		return false
	}
	return true
}

func syncAttachment(rec *state.PluginRecord, a *state.Attachment, srcDir string, force bool) AttachmentSyncOutcome {
	outcome := AttachmentSyncOutcome{
		Scope:      a.Scope,
		Workspace:  a.Workspace,
		TargetPath: a.TargetPath,
	}

	if a.Scope == "workspace" && a.Workspace != "" {
		if _, err := os.Stat(a.Workspace); err != nil {
			if os.IsNotExist(err) {
				outcome.Status = "missing-workspace"
				return outcome
			}
			outcome.Status = "error"
			outcome.Error = err.Error()
			return outcome
		}
	}

	syncRes, err := syncer.Sync(syncer.SyncOptions{
		PluginID:      rec.ID,
		SourceType:    rec.SourceType,
		Source:        displaySource(rec),
		Ref:           rec.Ref,
		Subdir:        rec.Subdir,
		Commit:        rec.Commit,
		SourceDir:     srcDir,
		TargetDir:     a.TargetPath,
		ExpectedHash:  a.SyncedHash,
		ExpectedOwned: true,
		Force:         force,
	})
	if err != nil {
		if errors.Is(err, syncer.ErrTargetModified) {
			outcome.Status = "modified"
		} else {
			outcome.Status = "error"
		}
		outcome.Error = err.Error()
		return outcome
	}

	a.SyncedCommit = rec.Commit
	a.SyncedHash = syncRes.ContentHash
	a.SyncedAt = syncRes.SyncedAt
	if syncRes.Changed {
		outcome.Status = "synced"
	} else {
		outcome.Status = "unchanged"
	}
	return outcome
}

func inspectAttachmentSyncStatus(srcDir, storeCommit string, a state.Attachment) AttachmentSyncOutcome {
	outcome := AttachmentSyncOutcome{
		Scope:      a.Scope,
		Workspace:  a.Workspace,
		TargetPath: a.TargetPath,
	}
	srcHash, _ := syncer.HashDir(srcDir)
	outcome.Status = evaluateAttachmentState(a, storeCommit, srcHash)
	return outcome
}

func evaluateAttachmentState(a state.Attachment, storeCommit, srcHash string) string {
	if a.Scope == "workspace" && a.Workspace != "" {
		if _, err := os.Stat(a.Workspace); os.IsNotExist(err) {
			return "missing-workspace"
		}
	}
	info, err := syncer.InspectTarget(a.TargetPath)
	if err != nil {
		return "modified"
	}
	if !info.Exists {
		return "missing-target"
	}
	if a.SyncedHash != "" && info.CurrentHash != a.SyncedHash {
		return "modified"
	}
	if srcHash != "" && info.CurrentHash != srcHash {
		return "outdated"
	}
	if storeCommit != "" && a.SyncedCommit != "" && a.SyncedCommit != storeCommit {
		return "outdated"
	}
	return "in-sync"
}

func detectNameCollisions(pluginsDir, selfDirName, manifestName string) []string {
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return nil
	}
	var warnings []string
	for _, e := range entries {
		if !e.IsDir() || e.Name() == selfDirName || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		man, _, loadErr := manifest.Load(filepath.Join(pluginsDir, e.Name()))
		if loadErr != nil {
			continue
		}
		if man.EffectiveName(e.Name()) == manifestName {
			warnings = append(warnings, fmt.Sprintf("manifest name %q collides with sibling plugin %q in %s", manifestName, e.Name(), pluginsDir))
		}
	}
	return warnings
}

func auditPluginsDir(st *state.State, pluginsDir string) []DoctorIssue {
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return nil
	}
	var issues []DoctorIssue
	nameOwners := make(map[string][]string)

	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(pluginsDir, e.Name())
		if man, _, loadErr := manifest.Load(full); loadErr == nil {
			name := man.EffectiveName(e.Name())
			nameOwners[name] = append(nameOwners[name], e.Name())
		}

		info, inspErr := syncer.InspectTarget(full)
		if inspErr != nil || !info.HasMarker {
			continue
		}
		rec, ok := st.Plugins[info.Marker.PluginID]
		attached := false
		if ok {
			for _, a := range rec.Attachments {
				if a.TargetPath == full {
					attached = true
					break
				}
			}
		}
		if !ok || !attached {
			issues = append(issues, DoctorIssue{
				Kind:     "orphaned-target",
				Severity: "warning",
				PluginID: info.Marker.PluginID,
				Path:     full,
				Message:  "directory has an .agyplug.json marker but is not registered as an attachment in state.json",
			})
		}
	}

	var names []string
	for name := range nameOwners {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		dirs := nameOwners[name]
		if len(dirs) > 1 {
			sort.Strings(dirs)
			issues = append(issues, DoctorIssue{
				Kind:     "name-collision",
				Severity: "warning",
				Path:     pluginsDir,
				Message:  fmt.Sprintf("duplicate manifest name %q across directories: %s", name, strings.Join(dirs, ", ")),
			})
		}
	}
	return issues
}

func hasValidationFailure(findings []manifest.Finding, strict bool) bool {
	for _, f := range findings {
		if f.Severity == "error" {
			return true
		}
		if strict && f.Severity == "warning" {
			return true
		}
	}
	return false
}

func mergeFindings(builtin, agyFindings []manifest.Finding) []manifest.Finding {
	seen := make(map[string]bool, len(builtin)+len(agyFindings))
	var out []manifest.Finding
	for _, f := range append(append([]manifest.Finding(nil), builtin...), agyFindings...) {
		key := f.Severity + "|" + f.File + "|" + f.Message
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}
