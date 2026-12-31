package ssh

import (
	"fmt"
	"io"
	"strings"
	"time"

	"rodent.software/vole/metadata"
)

type migrationRepoResult struct {
	Repo                string `json:"repo"`
	Requests            int    `json:"requests"`
	LegacyFindings      int    `json:"legacy_findings"`
	ReviewsCreated      int    `json:"reviews_created"`
	CommentsMoved       int    `json:"comments_moved"`
	DiscussionRewritten int    `json:"discussion_rewritten"`
	AttachmentsMoved    int    `json:"attachments_moved"`
	Changed             bool   `json:"changed"`
	Commit              string `json:"commit,omitempty"`
	DryRun              bool   `json:"dry_run"`
	Error               string `json:"error,omitempty"`
}

func (s *Server) adminMigrate(action string, args []string, actor string) (any, adminRender, error) {
	if action != "reviews" {
		return nil, nil, &adminUsageError{msg: "usage: vole-admin migrate reviews [--repo <name>] [--dry-run]"}
	}
	f, err := parseAdminFlags(args, adminFlagSpec{long: "repo", short: "r"}, adminFlagSpec{long: "dry-run", boolean: true})
	if err != nil {
		return nil, nil, err
	}
	if len(f.rest) > 0 {
		return nil, nil, &adminUsageError{msg: fmt.Sprintf("unexpected argument %q", f.rest[0])}
	}
	only := strings.TrimSpace(f.one("repo"))
	dryRun := f.has("dry-run")
	metas, err := s.cfg.Instance.Repos.List()
	if err != nil {
		return nil, nil, err
	}
	results := make([]migrationRepoResult, 0, len(metas))
	found := false
	changedAny := false
	for _, m := range metas {
		if only != "" && m.Name != only {
			continue
		}
		found = true
		item := migrationRepoResult{Repo: m.Name, DryRun: dryRun}
		report, err := metadata.MigrateReviewFormat(m.Git(), actor, dryRun)
		if err != nil {
			item.Error = err.Error()
			results = append(results, item)
			if only != "" {
				return nil, nil, err
			}
			continue
		}
		if report != nil {
			item.Requests = report.Requests
			item.LegacyFindings = report.LegacyFindings
			item.ReviewsCreated = report.ReviewsCreated
			item.CommentsMoved = report.CommentsMoved
			item.DiscussionRewritten = report.DiscussionRewritten
			item.AttachmentsMoved = report.AttachmentsMoved
			item.Changed = report.Changed
			item.Commit = report.Commit
			if report.Changed {
				changedAny = true
			}
		}
		if !dryRun && report != nil && report.Changed && report.Commit != "" {
			if s.cfg.Instance.Runs != nil {
				_ = s.cfg.Instance.Runs.SetCursor(m.Name, metadata.Ref, report.Commit, time.Now().UTC())
			}
		}
		results = append(results, item)
	}
	if only != "" && !found {
		return nil, nil, fmt.Errorf("no repository named %q", only)
	}
	if !dryRun && changedAny && s.cfg.Instance.Index != nil {
		if _, err := s.cfg.Instance.Index.Rebuild(s.cfg.Instance.Repos); err != nil {
			return nil, nil, fmt.Errorf("repositories migrated, but the index rebuild failed: %w", err)
		}
	}
	return results, func(out, errOut io.Writer) {
		for _, item := range results {
			verb := "migrated"
			if item.DryRun {
				verb = "would migrate"
			}
			if !item.Changed {
				verb = "already current"
			}
			fmt.Fprintf(out, "%s: %s: reviews=%d comments=%d legacy=%d changed=%t",
				item.Repo, verb, item.ReviewsCreated, item.CommentsMoved, item.LegacyFindings, item.Changed)
			if item.Commit != "" {
				fmt.Fprintf(out, " commit=%s", item.Commit)
			}
			if item.Error != "" {
				fmt.Fprintf(out, " error=%s", item.Error)
			}
			fmt.Fprintln(out)
		}
	}, nil
}
