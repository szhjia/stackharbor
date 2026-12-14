package supervisor

import (
	"context"
	"sync"

	"github.com/szhjia/stackharbor/internal/control"
)

// Legacy Compose dependencies have no graph entry of their own. Coalesce
// their ordered "up" calls for overlapping starts only, never across separate
// batches. Physical keys and container evidence are still checked by Execute.
type legacyStart struct {
	users  int
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
	err    error
}

// Called with s.mu held before registering any service goroutines.
func (s *Session) claimLegacyLocked(names []string) {
	if len(names) > 0 && s.legacyStarts == nil {
		s.legacyStarts = make(map[string]*legacyStart)
	}
	for _, name := range names {
		if s.legacyStarts[name] == nil {
			ctx, cancel := context.WithCancel(s.ctx)
			s.legacyStarts[name] = &legacyStart{ctx: ctx, cancel: cancel, done: make(chan struct{})}
		}
		s.legacyStarts[name].users++
	}
}

func (s *Session) releaseLegacyLocked(names []string) {
	for _, name := range names {
		slot := s.legacyStarts[name]
		slot.users--
		if slot.users == 0 {
			slot.cancel()
			delete(s.legacyStarts, name)
		}
	}
}

func (s *Session) ensureLegacy(ctx context.Context, names []string) error {
	order, err := s.docker.DependencyOrder(names)
	if err != nil {
		return err
	}
	for _, name := range order {
		s.mu.Lock()
		slot := s.legacyStarts[name]
		s.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if slot == nil {
			return context.Canceled
		}
		// The first consumer can be stopped before the shared "up" returns.
		// Its cancellation must only detach that waiter.
		slot.once.Do(func() {
			shared := control.InheritResourceLocks(slot.ctx, ctx)
			s.workers.Add(1)
			go func() {
				defer s.workers.Done()
				defer close(slot.done)
				slot.err = s.docker.Action(shared, "start", []string{name})
			}()
		})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-slot.done:
		}
		if slot.err != nil {
			return slot.err
		}
	}
	return nil
}
