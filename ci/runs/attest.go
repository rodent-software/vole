package runs

// Who reported a finished attempt, and where that is recorded.
//
// There is no signature here, deliberately. Attribution in this forge is established
// once, at the push boundary: the SSH handshake resolves the connection to an account,
// and `pre-receive` refuses a record that names anybody but the account that pushed it.
// That is the same mechanism every other claim in the system uses — an issue's author,
// a comment's, an approval's — and it is enforced in one place rather than in four.
//
// What it does not give you is a proof that travels with a clone: a reader of a bare
// repository has to trust that the instance enforced the rule. That is the trade this
// project makes everywhere. The instance's promise is kept by recording what it decided,
// in one log (see the push log in the hook), because a trust-the-box model with no
// record is the worst of both.

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Attestation is who reported a run and, for a record imported from an old branch,
// the commit that carried it. In the current shape the attempt row is the record:
// CommitID is empty for anything stored since the move and is kept for legacy data.
type Attestation struct {
	RunID    string
	Attempt  int
	Signer   string
	CommitID string
	Created  time.Time
}

// StepDigest is the hash of a run's pinned steps. It is computed once, when the
// run is queued, and travels with the lease so both sides hash the same bytes.
func StepDigest(stepsJSON string) string {
	sum := sha256.Sum256([]byte(stepsJSON))
	return hex.EncodeToString(sum[:])
}
