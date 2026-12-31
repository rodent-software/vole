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

type reviewCommentInput struct {
	Body         string             `json:"body"`
	Message      string             `json:"message"`
	Text         string             `json:"text"`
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
	State    string               `json:"state"`
	Summary  string               `json:"summary"`
	Body     string               `json:"body"`
	Message  string               `json:"message"`
	Text     string               `json:"text"`
	Comments []reviewCommentInput `json:"comments"`
	Replies  []reviewCommentInput `json:"replies"`
	Resolves reviewStringList     `json:"resolves"`
	Resolve  reviewStringList     `json:"resolve"`
	Threads  []reviewThreadInput  `json:"threads"`
}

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

func decodeReviewDoc(data []byte, forceYAML bool) (*reviewDoc, error) {
	if !forceYAML && json.Valid(data) {
		var doc reviewDoc
		if err := decodeStrictJSON(data, &doc); err != nil {
			return nil, fmt.Errorf("cannot parse review input: %w", err)
		}
		return &doc, nil
	}
	var v any
	if yerr := yaml.Unmarshal(data, &v); yerr != nil {
		return nil, fmt.Errorf("cannot parse review input: %w", yerr)
	}
	b, merr := json.Marshal(normalizeYAML(v))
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

func buildReviewComment(c *client.Branch, r *metadata.Request, author string, now time.Time, in reviewCommentInput) (*metadata.Comment, error) {
	body := firstNonEmpty(in.Body, in.Message, in.Text)
	if strings.TrimSpace(body) == "" {
		return nil, usagef("a review comment needs a body")
	}
	cm, err := metadata.NewReviewComment(body, author, now)
	if err != nil {
		return nil, err
	}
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
	if path != "" {
		if line < 1 {
			return nil, usagef("--path needs --line <n> (the line the comment is about)")
		}
		if side == "" {
			side = "new"
		}
		if side != "new" && side != "old" {
			return nil, usagef("--side must be new (the head's file) or old (what it changed from)")
		}
		anchor, aerr := client.AnchorFor(c, r, path, line, side)
		if aerr != nil {
			return nil, aerr
		}
		cm.Anchor = anchor
	} else if line != 0 || side != "" {
		return nil, usagef("--line and --side only mean something with --path")
	}
	arts, uploadPaths, err := parseReviewAttachments(in.Attachments)
	if err != nil {
		return nil, err
	}
	uploadPaths = append(uploadPaths, in.Attach...)
	if len(uploadPaths) > 0 {
		uploaded, err := uploadAttachmentsTo(c, uploadPaths, os.Stderr)
		if err != nil {
			return nil, err
		}
		arts = append(arts, uploaded...)
	}
	cm.Attachments = arts
	cm.Head = r.Head
	return cm, nil
}

type reviewCommentJSON struct {
	ID      string `json:"id"`
	ReplyTo string `json:"reply_to,omitempty"`
	Path    string `json:"path,omitempty"`
	Side    string `json:"side,omitempty"`
	Line    int    `json:"line,omitempty"`
	Blob    string `json:"blob,omitempty"`
}

type reviewOutput struct {
	ChangeRequest string              `json:"change_request"`
	ReviewID      string              `json:"review_id,omitempty"`
	ReviewState   string              `json:"review_state,omitempty"`
	Head          string              `json:"head,omitempty"`
	CommentIDs    []string            `json:"comment_ids"`
	ReplyIDs      []string            `json:"reply_ids,omitempty"`
	IDs           []string            `json:"ids"`
	Comments      []reviewCommentJSON `json:"comments"`
	Replies       []reviewCommentJSON `json:"replies"`
	Resolved      []string            `json:"resolved,omitempty"`
}

func commentJSON(c *metadata.Comment) reviewCommentJSON {
	item := reviewCommentJSON{ID: c.ID, ReplyTo: c.ReplyTo}
	if c.Anchor != nil {
		item.Path = c.Anchor.Path
		item.Side = c.Anchor.Side
		item.Line = c.Anchor.Line
		item.Blob = c.Anchor.Blob
	}
	return item
}

func runChangeReview(c *client.Branch, who *client.Actor, author, requestRef string, data []byte, reviewState string, batchMode, noPush bool, formatName string) error {
	switch formatName {
	case "", "json", "text", "ids":
	default:
		return usagef("--format must be json or text")
	}
	r, err := metadata.FindRequest(c.Repo, requestRef)
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(data)
	doc := &reviewDoc{}
	structured := batchMode || (len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed))
	if structured {
		doc, err = decodeReviewDoc(data, batchMode)
		if err != nil {
			return err
		}
	} else if len(trimmed) > 0 {
		doc.Summary = string(data)
	}
	state := strings.TrimSpace(reviewState)
	if doc.State != "" {
		if state != "" && state != doc.State {
			return usagef("conflicting review states %q and %q", state, doc.State)
		}
		state = doc.State
	}
	if state == "" {
		if structured {
			state = metadata.ReviewStateCommented
		} else {
			state = metadata.ReviewStateCommented
		}
	}
	if !metadata.ValidReviewState(state) {
		return usagef("--state must be commented, changes_requested, approved, or dismissed")
	}
	summary := firstNonEmpty(doc.Summary, doc.Body, doc.Message, doc.Text)
	if !structured && len(trimmed) > 0 {
		summary = string(data)
	}
	if !structured && (len(doc.Comments) > 0 || len(doc.Replies) > 0 || len(doc.Resolves) > 0 || len(doc.Threads) > 0) {
		return usagef("structured review comments need JSON or YAML input")
	}
	now := time.Now()
	seq := 0
	nextTime := func() time.Time {
		t := now.Add(time.Duration(seq) * time.Millisecond)
		seq++
		return t
	}
	batch := metadata.RequestReviewBatch{
		Review:       &metadata.Review{State: state, Body: summary},
		ExpectedBase: r.Base,
		ExpectedHead: r.Head,
	}
	for _, in := range doc.Comments {
		if firstNonEmpty(in.ReplyTo, in.ReplyToCamel, in.Thread) != "" {
			return usagef("put replies in the replies list, not comments")
		}
		cm, err := buildReviewComment(c, r, author, nextTime(), in)
		if err != nil {
			return err
		}
		batch.Comments = append(batch.Comments, cm)
	}
	for _, in := range doc.Replies {
		replyTo := strings.TrimSpace(firstNonEmpty(in.ReplyTo, in.ReplyToCamel, in.Thread))
		if replyTo == "" {
			return usagef("a reply needs reply_to naming the review comment it answers")
		}
		full, err := client.ResolveRequestCommentID(c, r.ID, replyTo)
		if err != nil {
			return err
		}
		body := firstNonEmpty(in.Body, in.Message, in.Text)
		if strings.TrimSpace(body) == "" {
			return usagef("a reply needs a body")
		}
		cm, err := metadata.NewReviewComment(body, author, nextTime())
		if err != nil {
			return err
		}
		cm.ReplyTo = full
		arts, uploadPaths, err := parseReviewAttachments(in.Attachments)
		if err != nil {
			return err
		}
		uploadPaths = append(uploadPaths, in.Attach...)
		if len(uploadPaths) > 0 {
			uploaded, err := uploadAttachmentsTo(c, uploadPaths, os.Stderr)
			if err != nil {
				return err
			}
			arts = append(arts, uploaded...)
		}
		cm.Attachments = arts
		batch.Replies = append(batch.Replies, cm)
		if in.Resolve {
			batch.Resolves = append(batch.Resolves, metadata.ReviewThreadResolution{CommentID: full, State: metadata.ThreadResolved})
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
		thState := th.State
		if th.Resolve != nil {
			if *th.Resolve {
				if thState == "" {
					thState = metadata.ThreadResolved
				}
			} else if thState == "" {
				thState = metadata.ThreadOpen
			}
		}
		if err := addResolve(id, thState); err != nil {
			return err
		}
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
	if result == nil {
		result = &metadata.RequestReviewResult{}
	}
	out := reviewOutput{ChangeRequest: r.ID}
	if result.Review != nil {
		out.ReviewID = result.Review.ID
		out.ReviewState = result.Review.State
		out.Head = result.Review.Head
	}
	for _, cm := range result.Comments {
		out.Comments = append(out.Comments, commentJSON(cm))
		out.CommentIDs = append(out.CommentIDs, cm.ID)
	}
	for _, cm := range result.Replies {
		out.Replies = append(out.Replies, commentJSON(cm))
		out.ReplyIDs = append(out.ReplyIDs, cm.ID)
	}
	out.Resolved = append(out.Resolved, result.Resolved...)
	if out.ReviewID != "" {
		out.IDs = append(out.IDs, out.ReviewID)
	}
	out.IDs = append(out.IDs, out.CommentIDs...)
	out.IDs = append(out.IDs, out.ReplyIDs...)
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
	verb := "submitted review on"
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

func runChangeReviewReply(c *client.Branch, who *client.Actor, author, requestRef, commentRef, body string, attach []string, resolve bool, noPush bool) error {
	r, err := metadata.FindRequest(c.Repo, requestRef)
	if err != nil {
		return err
	}
	parent, err := client.ResolveRequestCommentID(c, r.ID, commentRef)
	if err != nil {
		return err
	}
	now := time.Now()
	cm, err := metadata.NewReviewComment(body, author, now)
	if err != nil {
		return err
	}
	cm.ReplyTo = parent
	if len(attach) > 0 {
		uploaded, err := uploadAttachmentsTo(c, attach, os.Stderr)
		if err != nil {
			return err
		}
		cm.Attachments = uploaded
	}
	batch := metadata.RequestReviewBatch{Replies: []*metadata.Comment{cm}}
	if resolve {
		batch.Resolves = []metadata.ReviewThreadResolution{{CommentID: parent, State: metadata.ThreadResolved}}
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
	fmt.Fprintln(os.Stderr, "replied on review thread "+parent+" of "+r.ID)
	return nil
}
