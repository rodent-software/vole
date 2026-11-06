// Numbers are the short aliases people type: `#42` instead of a 26-character
// ULID.
//
// A number is not stored. It is the 1-based rank of the entity's creation commit
// in the metadata branch's history, counted over issues and change requests
// together, the way one forge counts both in a single sequence. Three things
// follow from deriving it rather than allocating it:
//
//   - No counter and no ledger. Nothing is written when an entity is created, so
//     there is no second serialized commit per issue and no number to lose.
//   - Existing repositories need no backfill. Every issue and request that is
//     already in history gets its number the first time anyone asks.
//   - The answer is the same on every clone and every instance serving the same
//     history, because it is a function of the commits, not of a server's state.
//
// The ULID stays the identity: paths, front matter, `closes:` lists, backlinks
// and the audit log are untouched. A number is a view of the history, so an
// admin rewind that rewrites that history renumbers what came after it. That is
// the one cost of not storing a copy, and it is why documentation calls a ULID
// the durable reference and `#42` a convenience.
package metadata

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/core/git"
)

// Kinds of numbered entity. A number is ambiguous without one, because issues
// and change requests share the sequence.
const (
	KindIssue   = "issue"
	KindRequest = "request"
)

var (
	// numberIssuePathRE and numberRequestPathRE match the tool that creates an
	// entity, not every file under it: a comment added to an existing issue in the
	// same commit must not take a number, and an approval never held one.
	numberIssuePathRE   = regexp.MustCompile(`^issues/([0-9A-HJKMNP-TV-Z]{26})/issue\.md$`)
	numberRequestPathRE = regexp.MustCompile("^" + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/change\.md$`)
	numberRE            = regexp.MustCompile(`^[0-9]{1,9}$`)
)

// Numbers maps entity ids to their creation rank and back.
type Numbers struct {
	byID map[string]int
	byNo map[int]string
	kind map[string]string
}

func newNumbers() *Numbers {
	return &Numbers{
		byID: map[string]int{},
		byNo: map[int]string{},
		kind: map[string]string{},
	}
}

// LoadNumbers reads the numbering of a metadata branch. It reads history rather
// than the current tree, so an entity that has since been deleted keeps the
// number it was given and no later entity takes it.
func LoadNumbers(g *git.Repo, ref string) (*Numbers, error) {
	commit, err := g.RevParse(ref)
	if err != nil {
		return nil, err
	}
	return LoadNumbersAt(g, commit)
}

// LoadNumbersAt numbers the entities a commit's history added. It takes the
// commit rather than a ref so the index can resolve the metadata branch once.
func LoadNumbersAt(g *git.Repo, commit string) (*Numbers, error) {
	if commit == "" {
		return newNumbers(), nil
	}
	groups, err := g.AddedPathsPerCommit(commit, IssuesDir, ChangesDir)
	if err != nil {
		return nil, err
	}
	return RankAdditions(groups), nil
}

// RankAdditions numbers the entities a history added, oldest commit first. It is
// the pure half of LoadNumbers, so the rules can be tested without a repository.
//
// Within one commit the order is the ULID's, which is creation order because a
// ULID starts with its timestamp. A path that is deleted and later re-added keeps
// its first number: an alias someone already quoted must not come to mean
// something else.
func RankAdditions(commits [][]string) *Numbers {
	n := newNumbers()
	next := 1
	for _, e := range Additions(commits) {
		if _, seen := n.byID[e.ID]; seen {
			continue
		}
		n.byID[e.ID] = next
		n.byNo[next] = e.ID
		n.kind[e.ID] = e.Kind
		next++
	}
	return n
}

// Entity is one thing the numbering sequence counts.
type Entity struct {
	ID   string
	Kind string
}

// Additions turns per-commit path lists into the entities those commits created,
// oldest commit first and ULID-ordered within one commit. It is the half of
// RankAdditions that an incremental refresh reuses: a range of new commits can
// be ranked without replaying the whole history.
func Additions(commits [][]string) []Entity {
	var out []Entity
	for _, paths := range commits {
		var batch []Entity
		for _, path := range paths {
			if m := numberIssuePathRE.FindStringSubmatch(path); m != nil {
				batch = append(batch, Entity{ID: m[1], Kind: KindIssue})
				continue
			}
			if m := numberRequestPathRE.FindStringSubmatch(path); m != nil {
				batch = append(batch, Entity{ID: m[1], Kind: KindRequest})
			}
		}
		sort.Slice(batch, func(i, j int) bool { return batch[i].ID < batch[j].ID })
		out = append(out, batch...)
	}
	return out
}

// Of returns the number an entity was given.
func (n *Numbers) Of(id string) (int, bool) {
	if n == nil {
		return 0, false
	}
	num, ok := n.byID[id]
	return num, ok
}

// At returns the entity a number names, and which kind it is.
func (n *Numbers) At(number int) (id, kind string, ok bool) {
	if n == nil {
		return "", "", false
	}
	id, ok = n.byNo[number]
	if !ok {
		return "", "", false
	}
	return id, n.kind[id], true
}

// Kind returns the kind of a numbered entity, or "" when it has no number.
func (n *Numbers) Kind(id string) string {
	if n == nil {
		return ""
	}
	return n.kind[id]
}

// Len is how many entities have a number.
func (n *Numbers) Len() int {
	if n == nil {
		return 0
	}
	return len(n.byID)
}

// TrimReference removes the decoration a typed reference carries: surrounding
// space and the leading `#` of `#42`. Every id-taking surface trims it, so the way
// someone writes a reference in prose is the way they may pass it on the command
// line.
func TrimReference(given string) string {
	return strings.TrimPrefix(strings.TrimSpace(given), "#")
}

// ParseNumber reports whether a typed id is a number rather than a ULID or a
// ULID prefix. A leading `#` is accepted. Length is the discriminator: a ULID is
// 26 characters, so a shorter run of digits cannot be one and is read as an
// alias. Nothing a person types is ambiguous between the two.
func ParseNumber(given string) (int, bool) {
	if !numberRE.MatchString(TrimReference(given)) {
		return 0, false
	}
	num, err := strconv.Atoi(TrimReference(given))
	if err != nil || num < 1 {
		return 0, false
	}
	return num, true
}
