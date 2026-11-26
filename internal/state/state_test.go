package state

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tunaflsh/agyplug/internal/config"
)

func testPaths(t *testing.T) config.Paths {
	t.Helper()
	dir := t.TempDir()
	return config.Paths{
		DataDir:          dir,
		StoreDir:         filepath.Join(dir, "store"),
		StateFile:        filepath.Join(dir, "state.json"),
		LockFile:         filepath.Join(dir, "state.lock"),
		GlobalPluginsDir: filepath.Join(dir, "global"),
	}
}

func TestStoreRoundtripAndConcurrency(t *testing.T) {
	store := NewStore(testPaths(t))

	st, err := store.Load()
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if st.SchemaVersion != SchemaVersion || len(st.Plugins) != 0 {
		t.Fatalf("unexpected empty state: %+v", st)
	}

	now := time.Now().UTC().Truncate(time.Second)
	err = store.WithLock(func(s *State) (bool, error) {
		s.Plugins["cua-driver"] = &PluginRecord{
			ID:         "cua-driver",
			SourceType: "git",
			URL:        "https://github.com/WeZZard/antigravity-cua-driver.git",
			Commit:     "abc1234",
			AddedAt:    now,
			UpdatedAt:  now,
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("WithLock save: %v", err)
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("plug-%d", idx)
			if lockErr := store.WithLock(func(s *State) (bool, error) {
				s.Plugins[id] = &PluginRecord{ID: id, SourceType: "local"}
				return true, nil
			}); lockErr != nil {
				t.Errorf("concurrent WithLock %d: %v", idx, lockErr)
			}
		}(i)
	}
	wg.Wait()

	final, err := store.Load()
	if err != nil {
		t.Fatalf("Load final: %v", err)
	}
	if len(final.Plugins) != 9 {
		t.Fatalf("len(Plugins) = %d, want 9", len(final.Plugins))
	}
}
