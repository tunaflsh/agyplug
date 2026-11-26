package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/tunaflsh/agyplug/internal/config"
)

const SchemaVersion = 1

// State is the persisted agyplug registry stored at state.json.
type State struct {
	SchemaVersion int                      `json:"schemaVersion"`
	Plugins       map[string]*PluginRecord `json:"plugins"`
}

// PluginRecord describes one managed plugin in agyplug's store and its active attachments.
type PluginRecord struct {
	ID           string       `json:"id"`
	SourceType   string       `json:"sourceType"`
	URL          string       `json:"url,omitempty"`
	LocalPath    string       `json:"localPath,omitempty"`
	Subdir       string       `json:"subdir,omitempty"`
	Ref          string       `json:"ref,omitempty"`
	Commit       string       `json:"commit,omitempty"`
	ManifestName string       `json:"manifestName,omitempty"`
	Version      string       `json:"version,omitempty"`
	Description  string       `json:"description,omitempty"`
	AddedAt      time.Time    `json:"addedAt"`
	UpdatedAt    time.Time    `json:"updatedAt"`
	Attachments  []Attachment `json:"attachments,omitempty"`
}

// Attachment records one materialized target installation (global or per-workspace).
type Attachment struct {
	Scope        string    `json:"scope"`
	Workspace    string    `json:"workspace,omitempty"`
	TargetPath   string    `json:"targetPath"`
	GitExcluded  bool      `json:"gitExcluded,omitempty"`
	SyncedCommit string    `json:"syncedCommit,omitempty"`
	SyncedHash   string    `json:"syncedHash,omitempty"`
	SyncedAt     time.Time `json:"syncedAt"`
}

// Store manages locked reads and atomic writes of State.
type Store struct {
	Paths config.Paths
}

// NewStore creates a Store bound to paths.
func NewStore(paths config.Paths) *Store {
	return &Store{Paths: paths}
}

// Load reads state.json under a shared file lock, returning an initialized empty State if absent.
func (s *Store) Load() (*State, error) {
	var st *State
	err := s.withFileLock(syscall.LOCK_SH, func() error {
		var loadErr error
		st, loadErr = s.readStateUnlocked()
		return loadErr
	})
	return st, err
}

// WithLock acquires an exclusive file lock, loads State, invokes fn, and atomically saves if dirty.
func (s *Store) WithLock(fn func(*State) (dirty bool, err error)) error {
	return s.withFileLock(syscall.LOCK_EX, func() error {
		st, err := s.readStateUnlocked()
		if err != nil {
			return err
		}
		dirty, fnErr := fn(st)
		if dirty {
			if saveErr := s.saveUnlocked(st); saveErr != nil {
				if fnErr != nil {
					return fmt.Errorf("%w (also failed saving state: %v)", fnErr, saveErr)
				}
				return saveErr
			}
		}
		return fnErr
	})
}

func (s *Store) withFileLock(how int, fn func() error) error {
	if err := os.MkdirAll(s.Paths.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data directory %s: %w", s.Paths.DataDir, err)
	}
	f, err := os.OpenFile(s.Paths.LockFile, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open lock file %s: %w", s.Paths.LockFile, err)
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		return fmt.Errorf("lock %s: %w", s.Paths.LockFile, err)
	}
	defer func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}()

	return fn()
}

func (s *Store) readStateUnlocked() (*State, error) {
	raw, err := os.ReadFile(s.Paths.StateFile)
	if err != nil {
		if os.IsNotExist(err) {
			return &State{
				SchemaVersion: SchemaVersion,
				Plugins:       make(map[string]*PluginRecord),
			}, nil
		}
		return nil, fmt.Errorf("read %s: %w", s.Paths.StateFile, err)
	}

	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.Paths.StateFile, err)
	}
	if st.SchemaVersion == 0 {
		st.SchemaVersion = SchemaVersion
	}
	if st.Plugins == nil {
		st.Plugins = make(map[string]*PluginRecord)
	}
	return &st, nil
}

func (s *Store) saveUnlocked(st *State) error {
	if st.SchemaVersion == 0 {
		st.SchemaVersion = SchemaVersion
	}
	if st.Plugins == nil {
		st.Plugins = make(map[string]*PluginRecord)
	}

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(s.Paths.StateFile), ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.Paths.StateFile); err != nil {
		return err
	}
	cleanup = false
	return nil
}
