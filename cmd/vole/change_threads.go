package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/client"
	"rodent.software/vole/core/git"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

type threadJSON struct {
	ID            string            `json:"id"`
	Author        string            `json:"author"`
	Created       string            `json:"created"`
	Body          string            `json:"body,omitempty"`
	Deleted       bool              `json:"deleted,omitempty"`
	ReviewID      string            `json:"review_id,omitempty"`
	Head          string            `json:"head,omitempty"`
	OlderRevision bool              `json:"older_revision,omitempty"`
	Anchor        *threadAnchorJSON `json:"anchor,omitempty"`
	State         string            `json:"state,omitempty"`
	ResolvedBy    string            `json:"resolved_by,omitempty"`
	ResolvedAt    string            `json:"resolved_at,omitempty"`
	ResolvedHead  string            `json:"resolved_head,omitempty"`
	Replies       []threadReplyJSON `json:"replies,omitempty"`
}

type threadAnchorJSON struct {
	Path    string `json:"path"`
	Side    string `json:"side"`
	Line    int    `json:"line"`
	Blob    string `json:"blob"`
	Current bool   `json:"current"`
}

type threadReplyJSON struct {
	ID      string `json:"id"`
	Author  string `json:"author"`
	Created string `json:"created"`
	Body    string `json:"body,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	Head    string `json:"head,omitempty"`
}

type reviewJSON struct {
	ID      string `json:"id"`
	Author  string `json:"author,omitempty"`
	Created string `json:"created,omitempty"`
	State   string `json:"state,omitempty"`
	Head    string `json:"head,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type threadsDocument struct {
	ChangeRequest string       `json:"change_request"`
	Head          string       `json:"head"`
	HeadRef       string       `json:"head_ref,omitempty"`
	Threads       []threadJSON `json:"threads"`
	Reviews       []reviewJSON `json:"reviews,omitempty"`
}

func printRequestThreads(c *client.Branch, r *metadata.Request, formatName string) error {
	doc := threadsDocument{ChangeRequest: r.ID, Head: r.Head, HeadRef: r.HeadRef}
	for _, rv := range r.Reviews {
		doc.Reviews = append(doc.Reviews, reviewJSON{
			ID: rv.ID, Author: rv.Author, Created: rv.Created.UTC().Format(time.RFC3339),
			State: rv.State, Head: rv.Head, Summary: rv.Body,
		})
	}
	roots, replies := buildThreads(r)
	for _, pair := range roots {
		root, reviewID := pair.comment, pair.reviewID
		item := threadJSON{
			ID:       root.ID,
			Author:   root.Author,
			Created:  root.Created.UTC().Format(time.RFC3339),
			Body:     root.Body,
			Deleted:  root.Deleted,
			ReviewID: reviewID,
			Head:     root.Head,
		}
		if root.Head == "" || (r.Head != "" && root.Head != r.Head) {
			item.OlderRevision = r.Head != ""
		}
		if root.Anchor != nil {
			item.Anchor = &threadAnchorJSON{
				Path: root.Anchor.Path, Side: root.Anchor.Side, Line: root.Anchor.Line,
				Blob: root.Anchor.Blob, Current: threadAnchorCurrent(c.Repo, r, root.Anchor, c.Remote),
			}
		}
		item.State = metadata.ThreadOpen
		if ts, ok := r.Threads[root.ID]; ok {
			item.State = ts.State
			item.ResolvedBy = ts.By
			item.ResolvedAt = ts.Created.UTC().Format(time.RFC3339)
			item.ResolvedHead = ts.Head
		}
		for _, reply := range replies[root.ID] {
			item.Replies = append(item.Replies, threadReplyJSON{
				ID: reply.ID, Author: reply.Author, Created: reply.Created.UTC().Format(time.RFC3339),
				Body: reply.Body, Deleted: reply.Deleted, Head: reply.Head,
			})
		}
		doc.Threads = append(doc.Threads, item)
	}
	if formatName == "json" {
		return json.NewEncoder(os.Stdout).Encode(doc)
	}
	for _, t := range doc.Threads {
		state := "open"
		if t.State == metadata.ThreadResolved {
			state = "resolved"
		}
		head := ""
		if t.Head != "" {
			head = " head " + format.ID(t.Head)
		}
		line := fmt.Sprintf("%s [%s]%s %s", t.ID, state, head, t.Author)
		if t.Anchor != nil {
			line += fmt.Sprintf(" %s:%d (%s)", t.Anchor.Path, t.Anchor.Line, t.Anchor.Side)
			if !t.Anchor.Current {
				line += " outdated"
			}
		}
		fmt.Println(line)
		for _, reply := range t.Replies {
			fmt.Printf("  %s %s %s\n", reply.ID, reply.Author, reply.Created)
		}
	}
	return nil
}

type threadRootPair struct {
	comment  *metadata.Comment
	reviewID string
}

func buildThreads(r *metadata.Request) ([]threadRootPair, map[string][]*metadata.Comment) {
	var all []*metadata.Comment
	reviewOf := map[string]string{}
	for ri := range r.Reviews {
		rv := &r.Reviews[ri]
		// Only comments from a changes_requested review are actionable findings;
		// commented and approved review notes have no open/resolved thread state.
		if rv.State != metadata.ReviewStateChangesRequested {
			continue
		}
		for ci := range rv.Comments {
			c := &rv.Comments[ci]
			all = append(all, c)
			reviewOf[c.ID] = rv.ID
		}
	}
	byID := map[string]*metadata.Comment{}
	for _, c := range all {
		byID[c.ID] = c
	}
	children := map[string][]*metadata.Comment{}
	var rootComments []*metadata.Comment
	for _, c := range all {
		if c.ReplyTo != "" && byID[c.ReplyTo] != nil && c.ReplyTo != c.ID {
			children[c.ReplyTo] = append(children[c.ReplyTo], c)
		} else {
			rootComments = append(rootComments, c)
		}
	}
	replies := map[string][]*metadata.Comment{}
	for _, root := range rootComments {
		seen := map[string]bool{root.ID: true}
		var walk func(string)
		walk = func(parent string) {
			for _, child := range children[parent] {
				if seen[child.ID] {
					continue
				}
				seen[child.ID] = true
				replies[root.ID] = append(replies[root.ID], child)
				walk(child.ID)
			}
		}
		walk(root.ID)
		sort.SliceStable(replies[root.ID], func(i, j int) bool {
			a, b := replies[root.ID][i], replies[root.ID][j]
			if !a.Created.Equal(b.Created) {
				return a.Created.Before(b.Created)
			}
			return a.ID < b.ID
		})
	}
	sort.SliceStable(rootComments, func(i, j int) bool {
		if !rootComments[i].Created.Equal(rootComments[j].Created) {
			return rootComments[i].Created.Before(rootComments[j].Created)
		}
		return rootComments[i].ID < rootComments[j].ID
	})
	roots := make([]threadRootPair, 0, len(rootComments))
	for _, root := range rootComments {
		roots = append(roots, threadRootPair{comment: root, reviewID: reviewOf[root.ID]})
	}
	return roots, replies
}

func threadAnchorCurrent(repo *git.Repo, r *metadata.Request, a *metadata.Anchor, remote string) bool {
	commit := r.Head
	if a.Side == "old" {
		base := ""
		for _, ref := range []string{"refs/remotes/" + remote + "/" + r.Base, "refs/heads/" + r.Base} {
			if sha, _ := repo.RevParse(ref); sha != "" {
				base = sha
				break
			}
		}
		if base == "" {
			return false
		}
		mb, err := repo.MergeBase(base, r.Head)
		if err != nil || mb == "" {
			return false
		}
		commit = mb
	}
	if commit == "" {
		return false
	}
	blob, err := repo.RevParseAny(commit + ":" + a.Path)
	return err == nil && blob != "" && strings.EqualFold(blob, a.Blob)
}
