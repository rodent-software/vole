package server

// Repository-scoped object storage needs a link per (repository, object). An instance
// that predates it has the pool and nothing else, so every LFS fetch would 404 until
// somebody knew to run `vole admin gc`. Rather than make that an upgrade note people skip, the
// server notices a store with no namespace and links it in the background on first boot.
//
// It is the safe half of gc: `Link` creates links and deletes nothing, so a pass that is
// interrupted leaves the store more reachable than it found it, and the next start simply
// finishes the job.

import (
	"os"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/forge"
)

// scopeLFSStore links an unscoped store into per-repository namespaces, in the
// background. It does nothing once a namespace exists, which is the marker.
func (s *Server) scopeLFSStore() {
	if s.LFS == nil || s.LFS.NamespaceExists() {
		return
	}
	go func() {
		start := time.Now()
		repos, err := s.Repos.List()
		if err != nil {
			s.Log.Warn("lfs: cannot list repositories for the scoping pass", "err", err)
			return
		}
		if len(repos) == 0 {
			return
		}
		scan := make([]forge.GCRepo, 0, len(repos))
		for _, m := range repos {
			scan = append(scan, forge.GCRepo{Name: m.Name, Dir: m.Dir})
		}
		// Run logs and artifacts are roots too, and they belong to the repository whose
		// run produced them.
		runOIDs := map[string][]string{}
		if _, err := os.Stat(s.Cfg.RunsDB()); err == nil {
			if rn, err := runs.Open(s.Cfg.RunsDB()); err == nil {
				if logs, err := rn.LogOIDs(); err == nil {
					for repo, oids := range logs {
						runOIDs[repo] = append(runOIDs[repo], oids...)
					}
				}
				if arts, err := rn.ArtifactOIDs(); err == nil {
					for repo, oids := range arts {
						runOIDs[repo] = append(runOIDs[repo], oids...)
					}
				}
				rn.Close()
			}
		}
		res, err := forge.GCLink(forge.GCOptions{Repos: scan, Store: s.LFS, RunOIDs: runOIDs})
		if err != nil {
			s.Log.Error("lfs: the store could not be linked to repositories; "+
				"objects stay unfetchable until `vole admin gc` succeeds", "err", err)
			return
		}
		s.Log.Info("lfs: linked objects into per-repository storage",
			"repos", len(scan), "objects", res.Linked, "took", time.Since(start).Round(time.Millisecond))
		for _, p := range res.Problems {
			s.Log.Warn("lfs: link", "problem", p)
		}
	}()
}
