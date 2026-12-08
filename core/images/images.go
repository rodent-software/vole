// Package images reads the Paca image store in a repository.
//
// Paca keeps its images on one ordinary branch, refs/heads/paca by default: an
// index.json that names each image and its tags, a manifest per digest under
// manifests/sha256/, and one Git LFS pointer per content blob under
// objects/sha256/. The blobs themselves live in the instance's LFS store, so this
// package reads metadata only and never downloads an image.
//
// The branch is a machine's store, not a source branch. Nothing here creates or
// writes it: Paca owns the layout, and Vole's job is to read it defensively so a
// malformed index cannot break the repository page.
package images

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/core/git"
)

const (
	// Branch is the artifacts branch every repository may have. The name is fixed:
	// a paca:// reference is resolved from the repository name, so a different
	// branch name per repository would need a lookup beside every reference.
	Branch = "paca"
	// Ref is the full ref of the artifacts branch.
	Ref = "refs/heads/" + Branch

	// indexPath, manifestsDir and objectsDir are Paca's layout. They are repeated
	// here rather than imported so Vole does not depend on Paca's Go module; the
	// shapes below are the contract both sides test.
	indexPath    = "index.json"
	manifestsDir = "manifests/sha256"
	objectsDir   = "objects/sha256"

	// maxIndexBytes bounds the index. An index past it is not a store this page
	// can render, and reading it would allocate whatever the pusher chose.
	maxIndexBytes = 4 << 20
	// maxTags bounds how many tags one page reads. Each tag costs a manifest parse;
	// the limit keeps a pathological store from spending the whole request budget
	// while still naming the images it could not show.
	maxTags = 500
)

// IsRef reports whether ref is the artifacts branch.
func IsRef(ref string) bool { return ref == Ref }

// IsBranch reports whether name is the artifacts branch name, without its ref
// prefix. It is the question a branch picker asks.
func IsBranch(name string) bool { return name == Branch }

// ErrIndexTooLarge means index.json is past the size a page will read.
var ErrIndexTooLarge = errors.New("images: index.json is too large to read")

// Descriptor names one content-addressed blob. It mirrors the Paca manifest.
type Descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// Manifest is one Paca image manifest as it is stored in the branch.
type Manifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	MediaType     string            `json:"mediaType"`
	Config        Descriptor        `json:"config"`
	Blobs         []Descriptor      `json:"blobs,omitempty"`
	Annotations   map[string]string `json:"annotations,omitempty"`
}

// Tag is one mutable name in the index and the manifest it points at.
type Tag struct {
	// Name is the tag as written in index.json.
	Name string
	// Digest is the manifest digest the tag names.
	Digest string
	// Size is the sum of the config and blob sizes the manifest declares.
	Size int64
	// OS, Arch, DiskFormat and Boot come from the manifest annotations. They are
	// empty when a producer wrote no annotation, not when the platform is unknown.
	OS         string
	Arch       string
	DiskFormat string
	Boot       string
	// Updated is the time of the newest commit that touched this manifest. The
	// zero value means the branch's history could not be read.
	Updated time.Time
	// Reference is the paca:// name a client would pull.
	Reference string
	// Problem, when set, explains why this tag cannot be trusted: a digest that is
	// not sha256, a missing manifest, or bytes that do not hash to the digest they
	// are stored under. The tag is still listed, so a broken store is visible.
	Problem string
}

// Platform is the guest platform, or "" when the manifest does not say.
func (t Tag) Platform() string {
	if t.OS == "" || t.Arch == "" {
		return ""
	}
	return t.OS + "/" + t.Arch
}

// Image is one named image and its tags.
type Image struct {
	Name string
	Tags []Tag
}

// View is the whole artifacts branch as a page shows it.
type View struct {
	// Commit is the branch tip the view was read from.
	Commit string
	// Images are sorted by name; each image's tags are sorted by tag.
	Images []Image
	// Tags is how many tags the store names, including any past the read limit.
	Tags int
	// Truncated reports that Tags exceeds the tags this view read.
	Truncated bool
}

// indexDocument is the on-disk shape of index.json.
type indexDocument struct {
	SchemaVersion int `json:"schemaVersion"`
	Images        map[string]struct {
		Tags map[string]string `json:"tags"`
	} `json:"images"`
}

// Read returns the images on the artifacts branch.
//
// ok is false when the branch does not exist, which is the normal state before
// the first image push rather than an error. host and repository build the
// paca:// reference each tag is pulled by; host is the instance's SSH name, which
// is what Paca derives its reference prefix from.
//
// A malformed entry is reported on the tag it belongs to; only a branch that
// cannot be read at all, or an index past maxIndexBytes, is an error. The caller
// renders an empty state for the first case and an error for the second.
func Read(g *git.Repo, host, repository string) (*View, bool, error) {
	if g == nil {
		return nil, false, errors.New("images: no repository")
	}
	commit, err := g.RevParse(Ref)
	if err != nil || commit == "" {
		return nil, false, nil
	}
	v := &View{Commit: commit}
	entries, err := g.LsTreeR(commit)
	if err != nil {
		return nil, true, fmt.Errorf("images: read %s: %w", Ref, err)
	}
	// One pass builds the path-to-object map the manifests are read from, so a
	// tag naming a manifest Vole does not have is a missing entry rather than a
	// second git call that fails.
	objects := make(map[string]string, len(entries))
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		objects[e.Name] = e.SHA
	}
	indexSHA, ok := objects[indexPath]
	if !ok {
		// The branch exists but carries no index: an image push that failed halfway
		// is still an empty store for a reader, and the page says so.
		return v, true, nil
	}
	indexRaw, err := readBlob(g, indexSHA)
	if err != nil {
		return nil, true, fmt.Errorf("images: read %s: %w", indexPath, err)
	}
	var doc indexDocument
	if err := json.Unmarshal(indexRaw, &doc); err != nil {
		return nil, true, fmt.Errorf("images: %s is not valid JSON: %w", indexPath, err)
	}
	if doc.SchemaVersion != 0 && doc.SchemaVersion != 1 {
		return nil, true, fmt.Errorf("images: %s names schema version %d, which this Vole does not read", indexPath, doc.SchemaVersion)
	}

	// The manifests are read in one batch. The set is built from the index, so a
	// manifest no tag names is never paid for, and a digest repeated by several
	// tags is read once.
	needed := map[string]bool{}
	for _, img := range doc.Images {
		for _, digest := range img.Tags {
			if hex, ok := splitDigest(digest); ok {
				needed[manifestsDir+"/"+hex+".json"] = true
			}
		}
	}
	shas := make([]string, 0, len(needed))
	for path := range needed {
		if sha, ok := objects[path]; ok {
			shas = append(shas, sha)
		}
	}
	raw, err := g.BlobsBySHA(shas)
	if err != nil {
		return nil, true, fmt.Errorf("images: read manifests: %w", err)
	}
	byPath := make(map[string][]byte, len(needed))
	for path := range needed {
		if sha, ok := objects[path]; ok {
			if data, ok := raw[sha]; ok {
				byPath[path] = data
			}
		}
	}
	// One git log answers the age of every manifest, rather than one call per tag.
	touched, _ := g.TouchTimes(commit, manifestsDir)

	names := make([]string, 0, len(doc.Images))
	for name := range doc.Images {
		names = append(names, name)
	}
	sort.Strings(names)
	read := 0
	for _, name := range names {
		img := Image{Name: name}
		tags := doc.Images[name].Tags
		tagNames := make([]string, 0, len(tags))
		for tag := range tags {
			tagNames = append(tagNames, tag)
		}
		sort.Strings(tagNames)
		v.Tags += len(tagNames)
		for _, tag := range tagNames {
			if read >= maxTags {
				v.Truncated = true
				continue
			}
			read++
			img.Tags = append(img.Tags, readTag(tag, tags[tag], byPath, touched, host, repository, name))
		}
		if len(img.Tags) > 0 {
			v.Images = append(v.Images, img)
		}
	}
	return v, true, nil
}

// readTag resolves one index entry to the manifest it names. Every failure is a
// Problem on the tag: a store with one bad entry still lists the rest.
func readTag(name, digest string, manifests map[string][]byte,
	touched map[string]int64, host, repository, image string) Tag {
	tag := Tag{Name: name, Digest: digest, Reference: reference(host, repository, image, name)}
	hexPart, ok := splitDigest(digest)
	if !ok {
		tag.Problem = "the digest is not a sha256 digest"
		return tag
	}
	path := manifestsDir + "/" + hexPart + ".json"
	raw, ok := manifests[path]
	if !ok {
		tag.Problem = "the manifest is missing from the store"
		return tag
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != hexPart {
		tag.Problem = "the manifest does not hash to the digest it is stored under"
		return tag
	}
	if when, ok := touched[path]; ok && when > 0 {
		tag.Updated = time.Unix(when, 0).UTC()
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		tag.Problem = "the manifest is not valid JSON"
		return tag
	}
	if manifest.MediaType != "" && manifest.MediaType != "application/vnd.paca.image.v1+json" {
		tag.Problem = fmt.Sprintf("the manifest media type is %q, not a Paca image", manifest.MediaType)
		return tag
	}
	tag.Size = manifest.Config.Size
	for _, blob := range manifest.Blobs {
		tag.Size += blob.Size
	}
	tag.OS = manifest.Annotations["org.paca.guest.os"]
	tag.Arch = manifest.Annotations["org.paca.guest.arch"]
	tag.DiskFormat = manifest.Annotations["org.paca.disk-format"]
	tag.Boot = manifest.Annotations["org.paca.boot"]
	return tag
}

// readBlob returns a blob's bytes, refusing an index larger than the page reads.
func readBlob(g *git.Repo, sha string) ([]byte, error) {
	size, err := g.BlobSize(sha)
	if err != nil {
		return nil, err
	}
	if size > maxIndexBytes {
		return nil, ErrIndexTooLarge
	}
	return g.BlobBySHA(sha)
}

// splitDigest validates a digest and returns its hex part.
func splitDigest(digest string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(digest), "sha256:")
	if !ok || len(rest) != sha256.Size*2 {
		return "", false
	}
	if _, err := hex.DecodeString(rest); err != nil {
		return "", false
	}
	return rest, true
}

// reference is the exact pull name for a tag. Paca derives its reference prefix
// from the repository's SSH URL, which is "host/repository", so the image name
// inside the repository follows it.
func reference(host, repository, image, tag string) string {
	return "paca://" + host + "/" + repository + "/" + image + ":" + tag
}
