package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"rodent.software/vole/client"
	"rodent.software/vole/metadata"
)

// reviewCommentInput is one comment in a batch review payload. Fields mirror the
// individual `change comment` options so a caller can build the same content in
// one write; the aliases keep JSON/YAML payloads from other tools convenient.
type reviewCommentInput struct {
	Body         string             `json:"body"`
	Message      string             `json:"message"`
	Text         string             `json:"text"`
	Kind         string             `json:"kind"`
	Path         string             `json:"path"`
	File         string             `json:"file"`
	Line         int                `json:"line"`
	Side         string             `json:"side"`
	ReplyTo      string             `json:"reply_to"`
	ReplyToCamel string             `json:"replyTo"`
	Thread       string             `json:"thread"`
	Resolve      bool               `json:"resolve"`
	Anchor       *reviewAnchorInput `json:"anchor"`
	Attachments  json.RawMessage    `json:"attachments"`
	Attach       []string           `json:"attach"`
}

type reviewAnchorInput struct {
	Path string `json:"path"`
	File string `json:"file"`
	Line int    `json:"line"`
	Side string `json:"side"`
}

// reviewSummaryInput accepts either a plain string or a comment object, so the
// common `"summary": "..."` and an attachment-bearing summary both work.
type reviewSummaryInput struct {
	Set     bool
	Comment reviewCommentInput
}

func (s *reviewSummaryInput) UnmarshalJSON(data []byte) error {
	trim := bytes.TrimSpace(data)
	if len(trim) == 0 || bytes.Equal(trim, []byte("null")) {
		return nil
	}
	if trim[0] == '"' {
		var body string
		if err := json.Unmarshal(trim, &body); err != nil {
			return err
		}
		s.Set = true
		s.Comment.Body = body
		return nil
	}
	var c reviewCommentInput
	if err := decodeStrictJSON(trim, &c); err != nil {
		return err
	}
	s.Set = true
	s.Comment = c
	return nil
}

type reviewStringList []string

func (s *reviewStringList) UnmarshalJSON(data []byte) error {
	trim := bytes.TrimSpace(data)
	if len(trim) == 0 || bytes.Equal(trim, []byte("null")) {
		return nil
	}
	if trim[0] == '"' {
		var one string
		if err := json.Unmarshal(trim, &one); err != nil {
			return err
		}
		if strings.TrimSpace(one) != "" {
			*s = append(*s, one)
		}
		return nil
	}
	var many []string
	if err := json.Unmarshal(trim, &many); err != nil {
		return err
	}
	*s = append(*s, many...)
	return nil
}

type reviewThreadInput struct {
	ID        string `json:"id"`
	Comment   string `json:"comment"`
	CommentID string `json:"comment_id"`
	Resolve   *bool  `json:"resolve"`
	State     string `json:"state"`
}

type reviewDoc struct {
	Summary       reviewSummaryInput   `json:"summary"`
	Body          string               `json:"body"`
	Message       string               `json:"message"`
	Text          string               `json:"text"`
	Comments      []reviewCommentInput `json:"comments"`
	Findings      []reviewCommentInput `json:"findings"`
	Replies       []reviewCommentInput `json:"replies"`
	ThreadReplies []reviewCommentInput `json:"thread_replies"`
	Resolves      reviewStringList     `json:"resolves"`
	Resolve       reviewStringList     `json:"resolve"`
	Threads       []reviewThreadInput  `json:"threads"`
}

// decodeStrictJSON rejects unknown fields so a typo in a batch payload cannot
// silently drop review content while the rest of the batch is written.
func decodeStrictJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

func decodeReviewDoc(data []byte) (*reviewDoc, error) {
	if json.Valid(data) {
		var doc reviewDoc
		if err := decodeStrictJSON(data, &doc); err != nil {
			return nil, fmt.Errorf("cannot parse review input: %w", err)
		}
		return &doc, nil
	}
	// Accept YAML too: the metadata branch and workflow files are YAML, and a
	// caller writing a review payload by hand should not need a converter.
	var v any
	if yerr := yaml.Unmarshal(data, &v); yerr != nil {
		return nil, fmt.Errorf("cannot parse review input: %w", yerr)
	}
	norm := normalizeYAML(v)
	b, merr := json.Marshal(norm)
	if merr != nil {
		return nil, fmt.Errorf("cannot parse review input: %w", merr)
	}
	var doc reviewDoc
	if jerr := decodeStrictJSON(b, &doc); jerr != nil {
		return nil, fmt.Errorf("cannot parse review input: %w", jerr)
	}
	return &doc, nil
}

func normalizeYAML(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeYAML(val)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeYAML(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = normalizeYAML(x[i])
		}
		return out
	default:
		return v
	}
}

type reviewAttachmentInput struct {
	Name string `json:"name"`
	Path string `json:"path"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

func parseReviewAttachments(raw json.RawMessage) ([]metadata.Attachment, []string, error) {
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 || bytes.Equal(trim, []byte("null")) {
		return nil, nil, nil
	}
	items := []json.RawMessage{trim}
	if trim[0] == '[' {
		if err := json.Unmarshal(trim, &items); err != nil {
			return nil, nil, fmt.Errorf("attachments must be a list: %w", err)
		}
	}
	var arts []metadata.Attachment
	var paths []string
	for _, item := range items {
		item = bytes.TrimSpace(item)
		if len(item) == 0 {
			continue
		}
		switch item[0] {
		case '"':
			var path string
			if err := json.Unmarshal(item, &path); err != nil {
				return nil, nil, err
			}
			if strings.TrimSpace(path) != "" {
				paths = append(paths, path)
			}
		case '{':
			var a reviewAttachmentInput
			if err := decodeStrictJSON(item, &a); err != nil {
				return nil, nil, err
			}
			name := a.Name
			if name == "" {
				name = a.Path
			}
			arts = append(arts, metadata.Attachment{Name: name, OID: a.OID, Size: a.Size})
		default:
			return nil, nil, fmt.Errorf("attachment must be a file path or an object with name, oid and size")
		}
	}
	return arts, paths, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func buildReviewComment(c *client.Branch, r *metadata.Request, author string, now time.Time,
	in reviewCommentInput, role, defaultKind string) (*metadata.Comment, []metadata.ReviewThreadResolution, error) {
	body := firstNonEmpty(in.Body, in.Message, in.Text)
	if strings.TrimSpace(body) == "" {
		return nil, nil, usagef("a comment needs a body")
	}
	cm, err := metadata.NewRequestComment(body, author, now)
	if err != nil {
		return nil, nil, err
	}
	var resolutions []metadata.ReviewThreadResolution

	path := firstNonEmpty(in.Path, in.File)
	line := in.Line
	side := strings.TrimSpace(in.Side)
	if in.Anchor != nil {
		if strings.TrimSpace(path) == "" {
			path = firstNonEmpty(in.Anchor.Path, in.Anchor.File)
		}
		if line == 0 {
			line = in.Anchor.Line
		}
		if side == "" {
			side = strings.TrimSpace(in.Anchor.Side)
		}
	}
	replyTo := strings.TrimSpace(firstNonEmpty(in.ReplyTo, in.ReplyToCamel, in.Thread))
	kind := strings.TrimSpace(in.Kind)

	switch role {
	case "summary":
		if kind != "" && kind != metadata.CommentKindComment {
			return nil, nil, usagef("the review summary is a comment, not a finding")
		}
		if path != "" || line != 0 || side != "" {
			return nil, nil, usagef("a review summary cannot be anchored")
		}
		if replyTo != "" || in.Resolve {
			return nil, nil, usagef("a review summary cannot be a reply or resolve a thread")
		}
		cm.Kind = metadata.CommentKindComment
	case "reply":
		if replyTo == "" {
			return nil, nil, usagef("a reply needs reply_to naming the comment it answers")
		}
		if path != "" || line != 0 || side != "" {
			return nil, nil, usagef("a reply cannot carry an anchor: a reply belongs to its parent thread")
		}
		if kind != "" && kind != metadata.CommentKindComment {
			return nil, nil, usagef("kind only belongs on a new top-level comment; replies belong to their parent thread")
		}
		if in.Resolve {
			// Reply and resolve the finding it answers, in the same commit.
			full, rerr := client.ResolveRequestCommentID(c, r.ID, replyTo)
			if rerr != nil {
				return nil, nil, rerr
			}
			resolutions = append(resolutions, metadata.ReviewThreadResolution{
				CommentID: full, State: metadata.ThreadResolved,
			})
			replyTo = full
		} else if replyTo != "" {
			full, rerr := client.ResolveRequestCommentID(c, r.ID, replyTo)
			if rerr != nil {
				return nil, nil, rerr
			}
			replyTo = full
		}
		cm.ReplyTo = replyTo
		cm.Kind = metadata.CommentKindComment
	default:
		if kind == "" {
			kind = defaultKind
		}
		if kind == "" {
			kind = metadata.CommentKindComment
		}
		if kind != metadata.CommentKindComment && kind != metadata.CommentKindFinding {
			return nil, nil, usagef("--kind must be comment or finding")
		}
		if replyTo != "" {
			if kind != metadata.CommentKindComment {
				return nil, nil, usagef("kind only belongs on a new top-level comment; replies belong to their parent thread")
			}
			if path != "" || line != 0 || side != "" {
				return nil, nil, usagef("a reply cannot carry an anchor: a reply belongs to its parent thread")
			}
			full, rerr := client.ResolveRequestCommentID(c, r.ID, replyTo)
			if rerr != nil {
				return nil, nil, rerr
			}
			cm.ReplyTo = full
			if in.Resolve {
				resolutions = append(resolutions, metadata.ReviewThreadResolution{
					CommentID: full, State: metadata.ThreadResolved,
				})
			}
		} else if path != "" {
			if line < 1 {
				return nil, nil, usagef("--path needs --line <n> (the line the comment is about)")
			}
			if side == "" {
				side = "new"
			}
			if side != "new" && side != "old" {
				return nil, nil, usagef("--side must be new (the head's file) or old (what it changed from)")
			}
			anchor, aerr := client.AnchorFor(c, r, path, line, side)
			if aerr != nil {
				return nil, nil, aerr
			}
			cm.Anchor = anchor
		} else if line != 0 || side != "" {
			return nil, nil, usagef("--line and --side only mean something with --path")
		}
		cm.Kind = kind
	}

	// Attachments: either already-uploaded pointers or local files to upload over
	// the same transfer path `change comment --attach` uses.
	arts, uploadPaths, err := parseReviewAttachments(in.Attachments)
	if err != nil {
		return nil, nil, err
	}
	uploadPaths = append(uploadPaths, in.Attach...)
	if len(uploadPaths) > 0 {
		uploaded, err := uploadAttachmentsTo(c, uploadPaths, os.Stderr)
		if err != nil {
			return nil, nil, err
		}
		arts = append(arts, uploaded...)
	}
	cm.Attachments = arts
	cm.Head = r.Head
	return cm, resolutions, nil
}

func runChangeReview(c *client.Branch, who *client.Actor, author, requestRef string, data []byte, noPush bool, formatName string) error {
	// Validate output format before uploading attachments or writing anything:
	// failing after the push would leave the review posted behind an error.
	switch formatName {
	case "", "json", "text", "ids":
	default:
		return usagef("--format must be json or text")
	}
	r, err := metadata.FindRequest(c.Repo, requestRef)
	if err != nil {
		return err
	}
	doc, err := decodeReviewDoc(data)
	if err != nil {
		return err
	}
	now := time.Now()
	// Give every comment in the batch its own millisecond so generated ULIDs sort
	// in payload order even though persisted timestamps have second precision.
	seq := 0
	nextTime := func() time.Time {
		t := now.Add(time.Duration(seq) * time.Millisecond)
		seq++
		return t
	}
	batch := metadata.RequestReviewBatch{}

	if doc.Summary.Set {
		cm, _, err := buildReviewComment(c, r, author, nextTime(), doc.Summary.Comment, "summary", metadata.CommentKindComment)
		if err != nil {
			return err
		}
		batch.Summary = cm
	} else if body := firstNonEmpty(doc.Body, doc.Message, doc.Text); strings.TrimSpace(body) != "" {
		cm, _, err := buildReviewComment(c, r, author, nextTime(), reviewCommentInput{Body: body}, "summary", metadata.CommentKindComment)
		if err != nil {
			return err
		}
		batch.Summary = cm
	}

	addTopLevel := func(in reviewCommentInput, defaultKind string) error {
		replyTo := firstNonEmpty(in.ReplyTo, in.ReplyToCamel, in.Thread)
		if replyTo != "" {
			cm, resolutions, err := buildReviewComment(c, r, author, nextTime(), in, "reply", defaultKind)
			if err != nil {
				return err
			}
			batch.Replies = append(batch.Replies, cm)
			batch.Resolves = append(batch.Resolves, resolutions...)
			return nil
		}
		cm, _, err := buildReviewComment(c, r, author, nextTime(), in, "comment", defaultKind)
		if err != nil {
			return err
		}
		batch.Comments = append(batch.Comments, cm)
		return nil
	}
	for _, in := range doc.Comments {
		if err := addTopLevel(in, metadata.CommentKindComment); err != nil {
			return err
		}
	}
	for _, in := range doc.Findings {
		if err := addTopLevel(in, metadata.CommentKindFinding); err != nil {
			return err
		}
	}
	for _, list := range [][]reviewCommentInput{doc.Replies, doc.ThreadReplies} {
		for _, in := range list {
			cm, resolutions, err := buildReviewComment(c, r, author, nextTime(), in, "reply", metadata.CommentKindComment)
			if err != nil {
				return err
			}
			batch.Replies = append(batch.Replies, cm)
			batch.Resolves = append(batch.Resolves, resolutions...)
		}
	}

	addResolve := func(given, state string) error {
		given = strings.TrimSpace(given)
		if given == "" {
			return nil
		}
		full, err := client.ResolveRequestCommentID(c, r.ID, given)
		if err != nil {
			return err
		}
		state = strings.TrimSpace(state)
		if state == "" || state == "resolved" {
			state = metadata.ThreadResolved
		} else if state == "open" || state == "unresolved" || state == "reopened" {
			state = metadata.ThreadOpen
		}
		batch.Resolves = append(batch.Resolves, metadata.ReviewThreadResolution{CommentID: full, State: state})
		return nil
	}
	for _, list := range []reviewStringList{doc.Resolves, doc.Resolve} {
		for _, id := range list {
			if err := addResolve(id, metadata.ThreadResolved); err != nil {
				return err
			}
		}
	}
	for _, th := range doc.Threads {
		id := firstNonEmpty(th.ID, th.Comment, th.CommentID)
		state := th.State
		if th.Resolve != nil {
			if *th.Resolve {
				if state == "" {
					state = metadata.ThreadResolved
				}
			} else if state == "" {
				state = metadata.ThreadOpen
			}
		}
		if err := addResolve(id, state); err != nil {
			return err
		}
	}

	if batch.Summary == nil && len(batch.Comments) == 0 && len(batch.Replies) == 0 && len(batch.Resolves) == 0 {
		return usagef("a review needs a summary, a comment, a reply, or a thread to resolve")
	}

	var result *metadata.RequestReviewResult
	reapply := func() error {
		res, err := metadata.WriteRequestReview(c.Repo, r.ID, batch, author, now)
		if err != nil {
			return err
		}
		result = res
		return nil
	}
	if err := reapply(); err != nil {
		return err
	}
	if result.Changed {
		if err := c.CommitAndPush(noPush, reapply); err != nil {
			return err
		}
	}
	// If a push race re-applied the batch, result is the latest application.
	if result == nil {
		result = &metadata.RequestReviewResult{}
	}

	out := reviewOutput{ChangeRequest: r.ID}
	if result.Summary != nil {
		out.SummaryID = result.Summary.ID
	}
	out.Comments = make([]reviewCommentJSON, 0, len(result.Comments))
	for _, cm := range result.Comments {
		out.Comments = append(out.Comments, commentJSON(cm))
		out.CommentIDs = append(out.CommentIDs, cm.ID)
	}
	out.Replies = make([]reviewCommentJSON, 0, len(result.Replies))
	for _, cm := range result.Replies {
		item := commentJSON(cm)
		item.ReplyTo = cm.ReplyTo
		out.Replies = append(out.Replies, item)
		out.ReplyIDs = append(out.ReplyIDs, cm.ID)
	}
	out.Resolved = append(out.Resolved, result.Resolved...)
	if result.Summary != nil {
		out.IDs = append(out.IDs, result.Summary.ID)
	}
	for _, cm := range result.Comments {
		out.IDs = append(out.IDs, cm.ID)
	}
	for _, cm := range result.Replies {
		out.IDs = append(out.IDs, cm.ID)
	}

	// A caller that wants the old bare-id convention can ask for text; JSON is the
	// default because a batch carries several ids and their roles.
	switch formatName {
	case "", "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			return err
		}
	case "text", "ids":
		for _, id := range out.IDs {
			fmt.Println(id)
		}
	}
	verb := "posted review on"
	if !result.Changed {
		verb = "no changes for review on"
	}
	note := verb + " " + r.ID
	if who != nil {
		if u := who.Page("changes", r.ID, ""); u != "" {
			note += " at " + u
		}
	}
	fmt.Fprintln(os.Stderr, note)
	return nil
}

type reviewCommentJSON struct {
	ID      string `json:"id"`
	Kind    string `json:"kind,omitempty"`
	ReplyTo string `json:"reply_to,omitempty"`
	Path    string `json:"path,omitempty"`
	Side    string `json:"side,omitempty"`
	Line    int    `json:"line,omitempty"`
	Blob    string `json:"blob,omitempty"`
}

type reviewOutput struct {
	ChangeRequest string              `json:"change_request"`
	SummaryID     string              `json:"summary_id,omitempty"`
	CommentIDs    []string            `json:"comment_ids"`
	ReplyIDs      []string            `json:"reply_ids,omitempty"`
	IDs           []string            `json:"ids"`
	Comments      []reviewCommentJSON `json:"comments"`
	Replies       []reviewCommentJSON `json:"replies"`
	Resolved      []string            `json:"resolved,omitempty"`
}

func commentJSON(c *metadata.Comment) reviewCommentJSON {
	item := reviewCommentJSON{ID: c.ID, Kind: c.Kind, ReplyTo: c.ReplyTo}
	if c.Anchor != nil {
		item.Path = c.Anchor.Path
		item.Side = c.Anchor.Side
		item.Line = c.Anchor.Line
		item.Blob = c.Anchor.Blob
	}
	return item
}
