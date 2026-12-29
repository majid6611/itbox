package api

import (
	"context"
	"log"
	"time"
)

// ensureLockoutPolicy sets the directory's account lockout rule, if there is a
// running directory to set it on.
func (s *Server) ensureLockoutPolicy(ctx context.Context) error {
	dir, available, err := s.directoryClient(ctx)
	if err != nil || !available {
		return err
	}
	return dir.EnsureLockoutPolicy()
}

// startLockoutPolicy keeps checking rather than doing it once: the directory can
// be installed, or restored from an older backup, while the server is running.
func (s *Server) startLockoutPolicy(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		last := ""
		for {
			// Logged once per problem: a directory that is still starting
			// would otherwise repeat itself every minute.
			message := ""
			if err := s.ensureLockoutPolicy(ctx); err != nil {
				message = err.Error()
			}
			if message != "" && message != last {
				log.Printf("directory lockout rule: %s", message)
			}
			last = message
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
