package lfs

// Locking, as the SSH adapter defines it.
//
// The HTTP locking API is the usual path for git-lfs, and it is a write surface — which
// this instance does not have, because its web is anonymous and read-only. The SSH
// transfer protocol carries the same operations over the connection that already
// carries the push, so the key that pushed is the key that locks, and there is no second
// endpoint to authenticate.
//
// The shapes are the spec's (git-lfs docs/proposals/ssh_adapter.md), not this
// implementation's invention:
//
//	lock                  args: path=, refname=      -> 201 + id, path, locked-at, ownername
//	                                                     409 + the same, for the holder
//	list-lock             args: path=, id=, cursor=,
//	                            limit=, refspec=      -> 200 + next-cursor, then lock specs
//	unlock <id>           args: force=, refname=     -> 200
//
// `lock` and `unlock` are upload-only; `list-lock` answers in a download session too,
// because a reader may want to see what is held before fetching.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/locks"
)

// argValue reads a `key=value` argument from the packets the client sent. The adapter
// defines arguments as key=value lines, so an unknown key is ignored rather than being
// an error — a future client may send more than this one knows about.
func argValue(args []string, key string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, key+"="); ok {
			return v
		}
	}
	return ""
}

// lockedAt renders the timestamp the way the HTTP API does: RFC 3339, second precision,
// UTC, so a client that parses one endpoint can parse the other.
func lockedAt(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// lockArgs is the argument block a client reads a lock out of, used for both a created
// lock and the conflicting one a 409 names.
func (t *Transfer) lockArgs(l locks.Lock) []string {
	return []string{
		"id=" + l.ID,
		"path=" + l.Path,
		"locked-at=" + lockedAt(l.LockedAt),
		"ownername=" + t.ownerName(l.Owner),
	}
}

func (t *Transfer) ownerName(accountID string) string {
	if t.Names != nil {
		if n := t.Names(accountID); n != "" {
			return n
		}
	}
	return accountID
}

// lock takes a lock on one path.
func (t *Transfer) lock(pr *pktReader, pw *pktWriter) error {
	args, err := pr.readUntilFlush()
	if err != nil {
		return err
	}
	if t.Locks == nil {
		return pw.statusLines(501, nil, []string{"locking is not configured on this server"})
	}
	if !t.CanWrite {
		return pw.statusLines(403, []string{t.denied()}, []string{t.denied()})
	}
	held, err := t.Locks.Create(t.RepoID, argValue(args, "path"), argValue(args, "refname"),
		t.AccountID, time.Now().UTC())
	switch {
	case errors.Is(err, locks.ErrConflict):
		// 409 is not a failure to the client: it is how the person learns who holds the
		// path, so the conflicting lock is in the arguments.
		return pw.statusLines(409, t.lockArgs(held), []string{t.heldBy(held)})
	case err != nil:
		if t.Log != nil {
			t.Log.Warn("lfs lock refused", "repo", t.Repo, "err", err)
		}
		return pw.statusLines(422, nil, []string{err.Error()})
	}
	if t.Log != nil {
		t.Log.Info("lfs lock", "repo", t.Repo, "path", held.Path, "user", t.AccountID)
	}
	return pw.statusLines(201, t.lockArgs(held), nil)
}

// heldBy is the sentence a person sees when somebody else holds the path. It names the
// holder, because "already locked" without a name is a dead end.
func (t *Transfer) heldBy(l locks.Lock) string {
	if l.Owner == t.AccountID {
		return fmt.Sprintf("%s is already locked by you", l.Path)
	}
	return fmt.Sprintf("%s is locked by %s", l.Path, t.ownerName(l.Owner))
}

// listLock answers both the list and the verify endpoints: a client asking in an upload
// session gets `owner ours|theirs` on every entry, which is what it partitions on.
func (t *Transfer) listLock(op string, pr *pktReader, pw *pktWriter) error {
	args, err := pr.readUntilFlush()
	if err != nil {
		return err
	}
	if t.Locks == nil {
		return pw.statusLines(501, nil, []string{"locking is not configured on this server"})
	}
	// Listing is a read: a download session may ask, and so may an upload session that
	// has no write access.
	if !t.CanRead {
		return pw.statusLines(403, []string{t.denied()}, []string{t.denied()})
	}
	limit := 0
	if v := argValue(args, "limit"); v != "" {
		limit, _ = strconv.Atoi(v)
	}
	found, next, err := t.Locks.List(t.RepoID, locks.Filter{
		Path:    argValue(args, "path"),
		ID:      argValue(args, "id"),
		Refspec: argValue(args, "refspec"),
		Cursor:  argValue(args, "cursor"),
		Limit:   limit,
	})
	if err != nil {
		return pw.statusLines(422, nil, []string{err.Error()})
	}
	var respArgs []string
	if next != "" {
		respArgs = append(respArgs, "next-cursor="+next)
	}
	// The lock-spec grammar repeats the id on every line so a client can group without
	// tracking state, and `owner` is only required in an upload session — but it is
	// always written, because the value is the same either way and a client that wants
	// it should not have to be in the right mode.
	lines := make([]string, 0, len(found)*5)
	for _, l := range found {
		owner := "theirs"
		if l.Owner == t.AccountID {
			owner = "ours"
		}
		lines = append(lines,
			"lock "+l.ID,
			"path "+l.ID+" "+l.Path,
			"locked-at "+l.ID+" "+lockedAt(l.LockedAt),
			"ownername "+l.ID+" "+t.ownerName(l.Owner),
			"owner "+l.ID+" "+owner,
		)
	}
	_ = op
	return pw.statusLines(200, respArgs, lines)
}

// unlock releases a lock. Force is the caller's decision: it is an ACL question, so this
// only reports whether the account was allowed to ask for it.
func (t *Transfer) unlock(lockID string, pr *pktReader, pw *pktWriter) error {
	args, err := pr.readUntilFlush()
	if err != nil {
		return err
	}
	if t.Locks == nil {
		return pw.statusLines(501, nil, []string{"locking is not configured on this server"})
	}
	if !t.CanWrite {
		return pw.statusLines(403, []string{t.denied()}, []string{t.denied()})
	}
	force := false
	if v := argValue(args, "force"); v != "" {
		force, _ = strconv.ParseBool(v)
	}
	// A force request from somebody who may not override is not force. Admins are the
	// only accounts that may release another person's lock, which is the same shape as
	// the force-push rule.
	force = force && t.IsAdmin
	released, err := t.Locks.Unlock(t.RepoID, lockID, t.AccountID, force, time.Now().UTC())
	switch {
	case errors.Is(err, locks.ErrNotFound):
		return pw.statusLines(404, nil, []string{"no such lock: " + lockID})
	case errors.Is(err, locks.ErrNotOwner):
		return pw.statusLines(403, nil, []string{fmt.Sprintf(
			"%s is held by %s; only its holder or an admin can release it",
			lockID, t.ownerName(""))})
	case err != nil:
		return pw.statusLines(422, nil, []string{err.Error()})
	}
	if t.Log != nil {
		t.Log.Info("lfs unlock", "repo", t.Repo, "path", released.Path, "user", t.AccountID)
	}
	return pw.statusLines(200, t.lockArgs(released), nil)
}
