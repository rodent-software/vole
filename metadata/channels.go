package metadata

// A channel is a mutable pointer to one immutable release: a stable URL that
// follows what maintainers promote, without moving the tag it points at.
//
// The pointer is a file, channels/<name>.md, for the same reasons the rest of the
// metadata branch is files: a move is a commit with an author and a time, it
// travels with a clone, and the reader needs no second store. The target tag is
// the release; the tag object sha is recorded so a rewritten tag is detected
// rather than silently followed.
//
// A channel names a release, not a package manager. The files a channel serves
// are the files attached to the target release, so a package layout is just a
// tree of paths; nothing here knows about apt, yum, or any other client.

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/core/git"
)

const (
	// ChannelsDir is the channel-pointer subtree. One file per channel.
	ChannelsDir = "channels"
	// maxChannelNameLen bounds the URL segment.
	maxChannelNameLen = 32
	// maxChannelDescription bounds the prose a channel page carries. A channel is
	// a pointer and a short note, not a second release page.
	maxChannelDescription = 8 << 10
	// maxChannelTagLen is generous for a tag name and still bounds a file.
	maxChannelTagLen = 200
)

var channelNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Channel is one mutable alias for a release.
type Channel struct {
	Name          string
	Release       string
	ReleaseObject string
	UpdatedBy     string
	UpdatedAt     time.Time
	Description   string
}

// ValidChannelName checks the URL segment. Channels are lowercase so the URL and
// the metadata filename cannot differ by case on a case-insensitive filesystem.
func ValidChannelName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("a channel needs a name")
	case len(name) > maxChannelNameLen:
		return fmt.Errorf("channel name is %d bytes, limit %d", len(name), maxChannelNameLen)
	case !channelNameRE.MatchString(name):
		return fmt.Errorf("channel name %q must be lowercase letters, digits, and dashes, starting with a letter or digit", name)
	}
	return nil
}

// ChannelPath is where one channel's pointer lives on the metadata branch.
func ChannelPath(name string) string { return ChannelsDir + "/" + name + ".md" }

// ChannelNameFromPath returns the channel named by a metadata path, if the path
// is exactly channels/<name>.md. A nested directory or another suffix is not a
// channel, and the validator refuses it at push time.
func ChannelNameFromPath(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, ChannelsDir+"/")
	if !ok || !strings.HasSuffix(rest, ".md") || strings.Contains(rest, "/") {
		return "", false
	}
	name := strings.TrimSuffix(rest, ".md")
	if ValidChannelName(name) != nil {
		return "", false
	}
	return name, true
}

// ValidChannelTag checks the target tag name as it is stored in the file. Git
// validates the ref itself; this keeps a hand edit from putting a control
// character or an unbounded value into the metadata tree.
func ValidChannelTag(tag string) error {
	switch {
	case tag == "":
		return fmt.Errorf("a channel needs a release tag")
	case len(tag) > maxChannelTagLen:
		return fmt.Errorf("release tag is %d bytes, limit %d", len(tag), maxChannelTagLen)
	}
	return ValidText(tag)
}

func validObjectID(id string) error {
	if len(id) != 40 && len(id) != 64 {
		return fmt.Errorf("release_object %q is not a 40- or 64-character object id", id)
	}
	if _, err := hex.DecodeString(id); err != nil {
		return fmt.Errorf("release_object %q is not hexadecimal", id)
	}
	return nil
}

func validateChannel(ch *Channel) error {
	var problems []string
	if err := ValidChannelName(ch.Name); err != nil {
		problems = append(problems, err.Error())
	}
	if err := ValidChannelTag(ch.Release); err != nil {
		problems = append(problems, err.Error())
	}
	if err := validObjectID(ch.ReleaseObject); err != nil {
		problems = append(problems, err.Error())
	}
	if strings.TrimSpace(ch.UpdatedBy) == "" {
		problems = append(problems, "updated_by is required")
	} else if err := ValidText(ch.UpdatedBy); err != nil {
		problems = append(problems, "updated_by: "+err.Error())
	}
	if ch.UpdatedAt.IsZero() {
		problems = append(problems, "updated_at is required")
	}
	if len(ch.Description) > maxChannelDescription {
		problems = append(problems, fmt.Sprintf("description is %d bytes, limit %d",
			len(ch.Description), maxChannelDescription))
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// renderChannel writes the frontmatter and body. The target object is a value,
// not a reference to the tag's current state: a tag rewritten after the pointer
// was written must not silently move the channel with it.
func renderChannel(ch *Channel) ([]byte, error) {
	d := NewDoc()
	d.Word("release", ch.Release)
	d.Word("release_object", ch.ReleaseObject)
	d.Word("updated_by", ch.UpdatedBy)
	d.Word("updated_at", ch.UpdatedAt.UTC().Format(time.RFC3339))
	return d.Bytes(strings.TrimRight(ch.Description, "\n"))
}

// ParseChannel reads one channel file. The name comes from the path, not from a
// field, so a renamed file is a different channel.
func ParseChannel(name string, raw []byte) (*Channel, error) {
	head, body, err := Split(raw)
	if err != nil {
		return nil, err
	}
	var fields struct {
		Release       string `yaml:"release"`
		ReleaseObject string `yaml:"release_object"`
		UpdatedBy     string `yaml:"updated_by"`
		UpdatedAt     string `yaml:"updated_at"`
	}
	if err := Decode(head, &fields); err != nil {
		return nil, err
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(fields.UpdatedAt))
	if err != nil {
		return nil, fmt.Errorf("updated_at: %w", err)
	}
	ch := &Channel{
		Name:          name,
		Release:       strings.TrimSpace(fields.Release),
		ReleaseObject: strings.TrimSpace(fields.ReleaseObject),
		UpdatedBy:     strings.TrimSpace(fields.UpdatedBy),
		UpdatedAt:     at.UTC(),
		Description:   strings.TrimSpace(body),
	}
	if err := validateChannel(ch); err != nil {
		return nil, err
	}
	return ch, nil
}

// LoadChannelsAt reads every channel on the metadata branch at commit, sorted by
// name. A malformed file is skipped: the push validator refuses it, and a reader
// must not fail the whole page because a hand edit landed in one file. The index
// and the web use this; the push boundary uses ChannelProblems.
func LoadChannelsAt(g *git.Repo, commit string) ([]Channel, error) {
	if commit == "" || commit == git.ZeroSHA {
		return nil, nil
	}
	files, err := readMetadata(g, commit, ChannelsDir)
	if err != nil {
		return nil, err
	}
	out := make([]Channel, 0, len(files))
	for path, raw := range files {
		name, ok := ChannelNameFromPath(path)
		if !ok {
			continue
		}
		ch, err := ParseChannel(name, []byte(raw))
		if err != nil {
			continue
		}
		out = append(out, *ch)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ChannelProblems validates every channels/ file at commit. The layout is closed:
// exactly channels/<name>.md, with a valid pointer. A target tag is not required
// to exist here, because a tag and the pointer that names it may arrive in one
// push or in either order; the reader resolves the target and reports a dangling
// channel.
func ChannelProblems(g *git.Repo, commit string) []string {
	if commit == "" || commit == git.ZeroSHA {
		return nil
	}
	files, err := readMetadata(g, commit, ChannelsDir)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for path, raw := range files {
		name, ok := ChannelNameFromPath(path)
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: channels are %s/<name>.md", path, ChannelsDir))
			continue
		}
		if _, err := ParseChannel(name, []byte(raw)); err != nil {
			if ve, ok := err.(*ValidationError); ok {
				for _, p := range ve.Problems {
					problems = append(problems, path+": "+p)
				}
				continue
			}
			problems = append(problems, path+": "+err.Error())
		}
	}
	sort.Strings(problems)
	return problems
}

// WriteChannel records one pointer on the metadata branch. The write is a normal
// commit-files compare-and-swap, so a move races like every other metadata write
// and re-applies on the new tip.
func WriteChannel(g *git.Repo, ref string, ch *Channel, message, author string) error {
	if err := validateChannel(ch); err != nil {
		return err
	}
	raw, err := renderChannel(ch)
	if err != nil {
		return err
	}
	_, err = git.CommitFiles(g, ref, func(files map[string][]byte) error {
		files[ChannelPath(ch.Name)] = raw
		return nil
	}, message, author)
	return err
}

// DeleteChannel removes one pointer. Removing a channel publishes nothing; the
// release it named keeps its files and its page.
func DeleteChannel(g *git.Repo, ref, name, message, author string) error {
	if err := ValidChannelName(name); err != nil {
		return err
	}
	_, err := git.CommitFiles(g, ref, func(files map[string][]byte) error {
		delete(files, ChannelPath(name))
		return nil
	}, message, author)
	return err
}
