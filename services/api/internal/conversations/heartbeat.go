package conversations

import (
	"context"
	"sync/atomic"
	"time"
)

func (s *Service) heartbeatLoop(stop, runCtx context.Context, lease RunLease, lost *atomic.Bool, cancelRun context.CancelFunc, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(s.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-stop.Done():
			return
		case <-runCtx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(stop, 3*time.Second)
			err := s.store.RenewLease(ctx, lease.RunID, lease.Generation, lease.OwnerID, time.Now().UTC().Add(s.leaseDuration))
			cancel()
			if err != nil {
				lost.Store(true)
				cancelRun()
				return
			}
		}
	}
}
