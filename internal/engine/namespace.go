package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/szhjia/stackharbor/internal/supervisor"
	"github.com/szhjia/stackharbor/internal/web"
)

// The cache or its parent may have been purged. Resolve surviving ancestors
// without recreating the retired namespace.
func previousNamespace(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if !os.IsNotExist(err) || filepath.Dir(path) == path {
		return real, err
	}
	parent, err := previousNamespace(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// Keep recovery gates and the selected workspace profile across the macOS
// default directory change. Validate old keys before rekeying, and leave
// the on-disk catalogue untouched until the next normal journal write.
func (s *stateStore) upgradeDefaultNamespace() error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	next, err := supervisor.DefaultControlDir()
	if err != nil {
		return err
	}
	old, err := previousNamespace(filepath.Join(base, "stackharbor"))
	if err != nil {
		return err
	}
	next, err = web.ResolveNamespace(next)
	if err != nil {
		return err
	}
	if old == next {
		return nil
	}
	for key, entry := range s.entries {
		if entry.Record.Namespace != old {
			continue
		}
		newKey := workspaceKey(next, entry.Record.Root)
		if s.entries[newKey] != nil {
			return fmt.Errorf("conflicting old and new default workspace records for %q; review both before migration", entry.Record.Root)
		}
		entry.Record.Namespace = next
		s.entries[newKey] = entry
		delete(s.entries, key)
	}
	return nil
}

// Refuse a parallel default engine during an upgrade. Never signal an older
// engine or remove its files; its workspaces may still be active.
func checkPreviousEngine() error {
	if runtime.GOOS != "darwin" || os.Getenv("STACKHARBOR_ENGINE_RUNTIME_DIR") != "" {
		return nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir, err := shortRuntime(filepath.Join(base, "stackharbor", "engine-run"))
	if err != nil {
		return err
	}
	fd, err := syscall.Open(filepath.Join(dir, "engine.lock"), syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("previous StackHarbor engine lock unavailable; close its workspaces before upgrading: %w", err)
	}
	return nil
}
