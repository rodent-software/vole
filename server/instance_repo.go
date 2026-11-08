package server

// The instance repository is reloaded on a short timer, the same trade the pages
// server makes for a site tip: a push is live within a couple of seconds, and a
// request never runs git. A load error keeps the previous snapshot; the warning
// is repeated only when the error changes, so a missing repository does not fill
// the log.

import (
	"context"
	"time"
)

const instanceRepoReload = 2 * time.Second

func (s *Server) watchInstanceRepo(ctx context.Context) {
	t := time.NewTicker(instanceRepoReload)
	defer t.Stop()
	last := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			err := s.InstanceRepo.Reload()
			switch {
			case err == nil:
				last = ""
			case err.Error() != last:
				s.Log.Warn("instance repository: cannot load", "repo", s.Cfg.InstanceRepo, "err", err)
				last = err.Error()
			}
		}
	}
}
