package runs

// What a finished attempt attests to, and where the attestation lives.
//
// The runner is the party that did the work, so the runner is the party that signs:
// an instance-key signature would just restate what the server already recorded, from
// the box the record is stored on. Since the record is a git commit (see record.go),
// the signature is git's own — the runner signs the commit it pushes, and that one
// signature covers the record's tree, its position in history and its message. There
// is no separate claim to sign, and nothing for the instance to sign or create on a
// runner's behalf.
//
// Attestation here is the queue's mirror of that fact, not the fact itself: the
// finished half of the database is derived from the branch, and the commit id is what
// a reader follows back to the bytes.

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Attestation is who reported a run and in which commit. The commit's SSH signature
// is the proof; this row exists so a page or a gate needs no tree walk.
type Attestation struct {
	RunID   string
	Attempt int
	// Fingerprint is the key of the reporting account that signed. It is recorded
	// because it is what makes a result answerable to one machine rather than one
	// person, and because `pre-receive` already checked it against the signature.
	Fingerprint string
	Signer      string
	CommitID    string
	Created     time.Time
}

// StepDigest is the hash of a run's pinned steps. It is computed once, when the
// run is queued, and travels with the lease so both sides hash the same bytes.
func StepDigest(stepsJSON string) string {
	sum := sha256.Sum256([]byte(stepsJSON))
	return hex.EncodeToString(sum[:])
}
