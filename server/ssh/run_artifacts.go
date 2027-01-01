package ssh

// Reading a run's published artifacts over the same key-authenticated channel
// as its log and metadata:
//
//	vole-run-artifacts <repository> <run-id>
//	vole-run-artifact  <repository> <run-id> <artifact-id-or-name>
//
// The list verb answers JSON metadata for the run's named artifact sets and
// flat outputs. The download verb streams a tar archive of the selected set's
// regular files, preserving their published paths and executable bits; the CLI
// extracts it with its own traversal and symlink checks.
//
// A job credential may read its own run's artifacts, a workflow-run consumer may
// read the triggering producer run's artifacts, and a normal job credential may
// read artifacts for the commit/change request it is processing. Every verb also
// requires the repository's read capability, exactly like the run page.

import (
	"archive/tar"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"path"
	"strings"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
	"rodent.software/vole/forge/access"
)

type artifactFileJSON struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	SizeInBytes int64  `json:"size_in_bytes"`
	ContentType string `json:"content_type"`
}

type artifactJSON struct {
	ID          string             `json:"id"`
	RunID       string             `json:"run_id"`
	Name        string             `json:"name"`
	Size        int64              `json:"size"`
	SizeInBytes int64              `json:"size_in_bytes"`
	ContentType string             `json:"content_type"`
	Files       []artifactFileJSON `json:"files"`
}

// resolveArtifactRun validates the shared repository/run arguments and applies
// the repository read capability and job-credential scope. Errors are written to
// out (the channel stderr for a download, stdout for metadata), and false means
// the caller must stop.
func (s *Server) resolveArtifactRun(out io.Writer, argv []string, user string, cred *runs.RunCredential, usage string, wantArgs int) (*runs.Run, string, bool) {
	if len(argv) != wantArgs {
		fmt.Fprintf(out, "vole: usage: %s\n", usage)
		return nil, "", false
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(out, "vole: invalid repository name\n")
		return nil, "", false
	}
	runID := strings.ToUpper(strings.TrimSpace(argv[2]))
	if !id.Valid(runID) {
		fmt.Fprintf(out, "vole: %q is not a run id; use the 26-character id from the run page\n", argv[2])
		return nil, "", false
	}
	if s.cfg.Runs == nil {
		fmt.Fprint(out, "vole: this instance has no CI queue\n")
		return nil, "", false
	}
	if s.cfg.LFS == nil {
		fmt.Fprint(out, "vole: this instance has no object store for artifacts\n")
		return nil, "", false
	}
	if cred != nil && cred.Repo != name {
		fmt.Fprintf(out, "vole: this job's credential is for %q, not %q\n", cred.Repo, name)
		return nil, "", false
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		fmt.Fprintf(out, "vole: repository %q not found\n", name)
		return nil, "", false
	}
	acl, err := m.ACL()
	if err != nil {
		fmt.Fprintf(out, "vole: cannot read access rules for %s\n", name)
		return nil, "", false
	}
	role := acl.EffectiveRole(user, s.cfg.Identity != nil && s.cfg.Identity.IsAdmin(user))
	if !role.AtLeast(access.Read) {
		fmt.Fprintf(out, "vole: %s may not read runs in %s\n", user, name)
		return nil, "", false
	}
	run, ok := s.runIn(out, name, runID)
	if !ok {
		return nil, "", false
	}
	if cred != nil {
		allowed, reason := s.artifactCredentialAllows(cred, run)
		if !allowed {
			fmt.Fprintf(out, "vole: %s\n", reason)
			return nil, "", false
		}
	}
	return run, name, true
}

// artifactCredentialAllows enforces the read-only job scope for artifacts. A
// workflow-run consumer's credential is tied to the producer run that triggered
// it (or its own run). A regular change-request/comment/issue job may read
// artifacts for runs on the same commit, branch, subject, or change-request
// head/base carried in its pinned event payload.
func (s *Server) artifactCredentialAllows(cred *runs.RunCredential, target *runs.Run) (bool, string) {
	consumer, err := s.cfg.Runs.Get(cred.RunID)
	if err != nil || consumer == nil {
		return false, "a job credential must name its own run"
	}
	if target.Repo != consumer.Repo {
		return false, "a job credential may only read artifacts in its own repository"
	}
	if consumer.TriggerRunID != "" {
		if target.ID == consumer.TriggerRunID || target.ID == consumer.ID {
			return true, ""
		}
		return false, "a job credential may only read artifacts of its triggering run"
	}
	if target.ID == consumer.ID || target.SHA == consumer.SHA {
		return true, ""
	}
	if consumer.Subject != "" && target.Subject == consumer.Subject {
		return true, ""
	}
	if consumer.Branch != "" && target.Branch == consumer.Branch {
		return true, ""
	}
	var ev struct {
		HeadSHA       string `json:"head_sha"`
		BaseSHA       string `json:"base_sha"`
		Commit        string `json:"commit"`
		Branch        string `json:"branch"`
		Ref           string `json:"ref"`
		ChangeRequest *struct {
			Head    string `json:"head"`
			Base    string `json:"base"`
			HeadRef string `json:"head_ref"`
		} `json:"change_request"`
	}
	if strings.TrimSpace(consumer.EventPayload) != "" && json.Unmarshal([]byte(consumer.EventPayload), &ev) == nil {
		shas := []string{ev.HeadSHA, ev.BaseSHA, ev.Commit}
		branches := []string{ev.Branch, ev.Ref}
		if ev.ChangeRequest != nil {
			shas = append(shas, ev.ChangeRequest.Head, ev.ChangeRequest.Base)
			branches = append(branches, ev.ChangeRequest.HeadRef)
		}
		for _, sha := range shas {
			if sha != "" && target.SHA == sha {
				return true, ""
			}
		}
		for _, branch := range branches {
			if branch != "" && (target.Branch == branch || strings.TrimPrefix(branch, "refs/heads/") == target.Branch) {
				return true, ""
			}
		}
	}
	return false, "a job credential may only read artifacts for its triggering run or the change it is processing"
}

// serveRunArtifacts writes artifact metadata as one JSON array. Named artifact
// sets are listed as addressable entries; flat outputs that are not part of a
// named set are listed individually so unnamed declarations still work.
func (s *Server) serveRunArtifacts(ch Session, argv []string, user string, cred *runs.RunCredential) int {
	run, _, ok := s.resolveArtifactRun(ch, argv, user, cred, "vole-run-artifacts <repository> <run-id>", 3)
	if !ok {
		return 129
	}
	entries, err := s.runArtifactEntries(run)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read artifacts for %s: %v\n", run.ID, err)
		return 1
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot encode artifacts for %s: %v\n", run.ID, err)
		return 1
	}
	if _, err := ch.Write(append(raw, '\n')); err != nil {
		s.cfg.Log.Warn("ssh: run artifact metadata write failed", "run", run.ID, "err", err)
		return 1
	}
	return 0
}

func (s *Server) runArtifactEntries(run *runs.Run) ([]artifactJSON, error) {
	sets, err := s.cfg.Runs.ArtifactSets(run.Repo, run.ID)
	if err != nil {
		return nil, err
	}
	entries := make([]artifactJSON, 0, len(sets))
	inSet := map[string]bool{}
	for _, set := range sets {
		files := make([]artifactFileJSON, 0, len(set.Files))
		var total int64
		for _, f := range set.Files {
			if !inSet[f.Name] {
				inSet[f.Name] = true
			}
			total += f.Size
			files = append(files, artifactFileJSON{
				Path: f.Name, Name: f.Name, Size: f.Size, SizeInBytes: f.Size,
				ContentType: artifactContentType(f.Name),
			})
		}
		entries = append(entries, artifactJSON{
			ID: set.Name, RunID: run.ID, Name: set.Name,
			Size: total, SizeInBytes: total, Files: files,
		})
	}
	flat, err := s.cfg.Runs.Artifacts(run.ID)
	if err != nil {
		return nil, err
	}
	for _, art := range flat {
		if inSet[art.Name] {
			continue
		}
		entry := artifactJSON{
			ID: art.Name, RunID: run.ID, Name: art.Name,
			Size: art.Size, SizeInBytes: art.Size,
			Files: []artifactFileJSON{{
				Path: art.Name, Name: art.Name, Size: art.Size, SizeInBytes: art.Size,
				ContentType: artifactContentType(art.Name),
			}},
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// serveRunArtifact streams one artifact as a tar archive on stdout. Every refusal
// goes to stderr so a redirected archive never contains an error message.
func (s *Server) serveRunArtifact(ch Session, argv []string, user string, cred *runs.RunCredential) int {
	out := ch.Stderr()
	run, _, ok := s.resolveArtifactRun(out, argv, user, cred, "vole-run-artifact <repository> <run-id> <artifact>", 4)
	if !ok {
		return 129
	}
	name := strings.TrimSpace(argv[3])
	if name == "" || len(name) > 256 || strings.ContainsAny(name, "\x00\r\n") {
		fmt.Fprint(out, "vole: invalid artifact name\n")
		return 129
	}
	files, err := s.artifactFilesByName(run, name)
	if err != nil {
		fmt.Fprintf(out, "vole: %v\n", err)
		return 1
	}
	if len(files) == 0 {
		fmt.Fprintf(out, "vole: run %s has no artifact %q\n", run.ID, name)
		return 1
	}
	for _, f := range files {
		size, err := s.cfg.LFS.Stat(run.Repo, f.OID)
		if err != nil {
			fmt.Fprintf(out, "vole: artifact %q file %s is not in the object store: %v\n", name, f.Name, err)
			return 1
		}
		if size != f.Size {
			fmt.Fprintf(out, "vole: artifact %q file %s size mismatch: stored %d, recorded %d\n", name, f.Name, size, f.Size)
			return 1
		}
	}
	tw := tar.NewWriter(ch)
	for _, f := range files {
		mode := f.Mode & 0o777
		if mode == 0 {
			mode = 0o644
		}
		hdr := &tar.Header{
			Name: f.Name, Mode: int64(mode), Size: f.Size,
			Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0).UTC(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			fmt.Fprintf(out, "vole: cannot write artifact %q: %v\n", name, err)
			return 1
		}
		file, _, err := s.cfg.LFS.Open(run.Repo, f.OID)
		if err != nil {
			fmt.Fprintf(out, "vole: cannot open artifact %q file %s: %v\n", name, f.Name, err)
			return 1
		}
		n, copyErr := io.CopyN(tw, file, f.Size)
		closeErr := file.Close()
		if copyErr != nil || n != f.Size || closeErr != nil {
			if copyErr != nil {
				fmt.Fprintf(out, "vole: cannot stream artifact %q file %s: %v\n", name, f.Name, copyErr)
			} else if closeErr != nil {
				fmt.Fprintf(out, "vole: cannot close artifact %q file %s: %v\n", name, f.Name, closeErr)
			} else {
				fmt.Fprintf(out, "vole: artifact %q file %s ended early (%d of %d bytes)\n", name, f.Name, n, f.Size)
			}
			return 1
		}
	}
	if err := tw.Close(); err != nil {
		fmt.Fprintf(out, "vole: cannot finish artifact %q archive: %v\n", name, err)
		return 1
	}
	return 0
}

func (s *Server) artifactFilesByName(run *runs.Run, name string) ([]runs.Artifact, error) {
	sets, err := s.cfg.Runs.ArtifactSets(run.Repo, run.ID)
	if err != nil {
		return nil, err
	}
	for _, set := range sets {
		if set.Name == name {
			return set.Files, nil
		}
	}
	flat, err := s.cfg.Runs.Artifacts(run.ID)
	if err != nil {
		return nil, err
	}
	for _, art := range flat {
		if art.Name == name {
			return []runs.Artifact{art}, nil
		}
	}
	return nil, nil
}

func artifactContentType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".md", ".markdown":
		return "text/markdown"
	case ".txt", ".log":
		return "text/plain"
	case ".json":
		return "application/json"
	case ".html", ".htm":
		return "text/html"
	case ".css":
		return "text/css"
	case ".js", ".mjs":
		return "text/javascript"
	}
	if ext != "" {
		if value := mime.TypeByExtension(ext); value != "" {
			if i := strings.IndexByte(value, ';'); i >= 0 {
				value = value[:i]
			}
			return strings.TrimSpace(value)
		}
	}
	return "application/octet-stream"
}
