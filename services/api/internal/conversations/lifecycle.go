package conversations

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

func (s *Service) BeginShutdown() {
	s.mu.Lock()
	s.shuttingDown = true
	s.mu.Unlock()
}

func (s *Service) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.shuttingDown = true
	cancels := make([]context.CancelFunc, 0, len(s.activeRuns))
	for _, cancel := range s.activeRuns {
		cancels = append(cancels, cancel)
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		s.activeWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for active executions: %w", ctx.Err())
	}
}

func (s *Service) beginRun(runID uuid.UUID, cancel context.CancelFunc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shuttingDown {
		return false
	}
	s.activeRuns[runID] = cancel
	s.activeWG.Add(1)
	return true
}

func (s *Service) endRun(runID uuid.UUID) {
	s.mu.Lock()
	delete(s.activeRuns, runID)
	s.mu.Unlock()
	s.activeWG.Done()
}

func (s *Service) isShuttingDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shuttingDown
}
