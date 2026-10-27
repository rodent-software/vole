package runs

// A finished attempt's record.
//
//	runs/<run id>/<attempt>/record.md           the result: what ran, what it exited
//	runs/<run id>/<attempt>/log                 pointer to the archived log (optional)
//	runs/<run id>/<attempt>/steps/<n>.md        one step's timing and log range (optional)
//	runs/<run id>/<attempt>/artifacts/<name>    pointer per published file
//
// The commit that adds it is signed by the runner with its SSH key, and that
// signature is the attestation. One signature covers the tree — every field in
// record.md and every pointer beside it — the parents and the message, so there is no
// second statement to sign, no claim format to keep in step with the files, and
// nothing for the instance to sign or create on the runner's behalf. A reader with
// the commit has the whole proof; `pre-receive` is where it is checked, against the
// account the SSH channel authenticated as.
//
// The record lives on the metadata branch so a plain `git clone` carries every
// result the forge recorded, the same reason issues and change requests live there.
// It rides the run's last push together with any release pointers the build
// published, so a release cannot carry bytes whose build has no record and a run
// costs one push rather than one per output.
//
// The log and artifacts are ordinary LFS pointer files, which is what makes them
// work without new machinery: the sweep already marks them and `pre-receive` pointer
// hygiene already fails a push whose pointer names an object the store does not have.
// Step files are small plain metadata files, not pointers: they describe the
// attempt's one archived log rather than standing in for another object.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/metadata"
)

// Dir is the top level of the run records on the metadata branch.
const Dir = "runs"

const (
	recordFile   = "record.md"
	logFile      = "log"
	stepsDir     = "steps"
	artifactsDir = "artifacts"
)

// StepResult is what one step did inside an attempt: when it ran, how long it took,
// how it exited, and where its output starts in the attempt's log. The log is one
// object per attempt, so a step's log is a byte range in it rather than a second
// upload. Old records have no step files; the fields are optional for exactly that
// reason, because a record is never rewritten.
type StepResult struct {
	Name     string
	Started  time.Time
	Finished time.Time
	Exit     int
	// LogOffset and LogSize locate the step's output in the attempt's log. A
	// zero LogSize means no output was captured for this step.
	LogOffset int64
	LogSize   int64
}

// Duration is how long the step took, zero when the record did not capture timing.
func (s StepResult) Duration() time.Duration {
	if s.Started.IsZero() || s.Finished.IsZero() || s.Finished.Before(s.Started) {
		return 0
	}
	return s.Finished.Sub(s.Started)
}

// Record is one finished attempt: what ran, what came of it, who says so.
type Record struct {
	RunID       string
	Attempt     int
	Repo        string
	Ref         string
	SHA         string
	Workflow    string
	WorkflowSHA string
	Job         string
	// StepsSHA is the digest of the steps pinned when the job was queued, so the
	// record covers what was actually run and not merely which file it came from.
	StepsSHA string
	Exit     int
	// Finished is the runner's own time for the end of the attempt. The commit
	// carries its own date as well; they are different facts and both are kept.
	Finished time.Time
	// Signer names the account that reported this. It is a claim by the writer, and
	// `pre-receive` is what makes it true: the push must come from that account, so a
	// record cannot be re-attributed to somebody else. It is not a signature, and it is
	// not checkable from a clone — attribution in this forge is established at the
	// boundary and recorded once, not carried in the object.
	Signer string
	// OS and Arch name the machine the runner ran the job on: the operating system
	// and architecture its binary was built for. They are claims by the writer, so
	// the signature covers them like every other field, and they are what lets a
	// result say which kind of machine produced it rather than only which job it
	// was. Both are empty on records written before the machine was recorded,
	// because a record is never rewritten.
	OS   string
	Arch string
	// Image, ImageFile, and ImageSHA name the environment the steps ran in.
	// Image is a registry reference or "file:<name>"; ImageFile and ImageSHA are
	// set for a definition under .vole/images. They are empty on records written
	// before jobs required an image. Runtime is the container runtime that ran it.
	Image     string
	ImageFile string
	ImageSHA  string
	Runtime   string
	// Log is nil when the attempt produced no log — an empty log is not uploaded.
	Log *lfs.Pointer
	// Steps are the steps that ran, in order. It is empty on records written
	// before step timing was recorded.
	Steps []StepResult
	// Artifacts are the files the attempt published.
	Artifacts []Artifact
	// Commit is the signed commit carrying the record: the newest commit that touched
	// it, so a later edit cannot leave the bytes with somebody else's signature. It is
	// filled in when a record is read back from git; a record about to be written has
	// none yet.
	Commit string
}

// RecordPath is where one attempt's record lives.
func RecordPath(runID string, attempt int) string {
	return fmt.Sprintf("%s/%s/%d", Dir, runID, attempt)
}

// Files renders the record as path -> content, relative to the repository root.
func (r Record) Files() (map[string][]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	doc := metadata.NewDoc()
	doc.Word("run", r.RunID)
	doc.Word("repo", r.Repo)
	doc.Word("ref", r.Ref)
	doc.Word("sha", r.SHA)
	doc.Word("workflow", r.Workflow)
	doc.Word("workflow_sha", r.WorkflowSHA)
	doc.Word("job", r.Job)
	doc.Word("steps_sha", r.StepsSHA)
	doc.Word("exit", strconv.Itoa(r.Exit))
	doc.Word("finished", r.Finished.UTC().Format(time.RFC3339))
	doc.Word("signer", r.Signer)
	if r.OS != "" {
		doc.Word("os", r.OS)
	}
	if r.Arch != "" {
		doc.Word("arch", r.Arch)
	}
	if r.Image != "" {
		doc.Word("image", r.Image)
	}
	if r.ImageFile != "" {
		doc.Word("image_file", r.ImageFile)
	}
	if r.ImageSHA != "" {
		doc.Word("image_sha", r.ImageSHA)
	}
	if r.Runtime != "" {
		doc.Word("runtime", r.Runtime)
	}
	head, err := doc.Bytes("")
	if err != nil {
		return nil, err
	}
	base := RecordPath(r.RunID, r.Attempt)
	files := map[string][]byte{base + "/" + recordFile: head}
	if r.Log != nil {
		files[base+"/"+logFile] = lfs.Pointer{OID: r.Log.OID, Size: r.Log.Size}.Encode()
	}
	for i, step := range r.Steps {
		doc := metadata.NewDoc()
		doc.Text("name", step.Name)
		doc.Word("started", step.Started.UTC().Format(time.RFC3339Nano))
		doc.Word("finished", step.Finished.UTC().Format(time.RFC3339Nano))
		doc.Word("exit", strconv.Itoa(step.Exit))
		doc.Word("log_offset", strconv.FormatInt(step.LogOffset, 10))
		doc.Word("log_size", strconv.FormatInt(step.LogSize, 10))
		data, err := doc.Bytes("")
		if err != nil {
			return nil, err
		}
		files[base+"/"+stepsDir+"/"+strconv.Itoa(i+1)+".md"] = data
	}
	for _, a := range r.Artifacts {
		files[base+"/"+artifactsDir+"/"+a.Name] = lfs.Pointer{OID: a.OID, Size: a.Size}.Encode()
	}
	return files, nil
}

// Validate refuses a record that could not be read back. It runs on both sides of
// the push: the runner will not push one it cannot read, and `pre-receive` will not
// accept one.
func (r Record) Validate() error {
	switch {
	case !id.Valid(r.RunID):
		return fmt.Errorf("runs: %q is not a run id", r.RunID)
	case r.Attempt < 1:
		return fmt.Errorf("runs: attempt %d is not a number", r.Attempt)
	case strings.TrimSpace(r.Repo) == "":
		return fmt.Errorf("runs: a record must name the repository it ran in")
	case strings.TrimSpace(r.Ref) == "" || strings.TrimSpace(r.SHA) == "":
		return fmt.Errorf("runs: a record must name the ref and the commit it ran on")
	case strings.TrimSpace(r.Workflow) == "" || strings.TrimSpace(r.Job) == "":
		return fmt.Errorf("runs: a record must name the workflow job")
	case strings.TrimSpace(r.StepsSHA) == "":
		return fmt.Errorf("runs: a record must name the steps it ran")
	case strings.TrimSpace(r.Signer) == "":
		return fmt.Errorf("runs: a record must name the account that reported it")
	case r.Finished.IsZero():
		return fmt.Errorf("runs: a record must say when the attempt ended")
	case r.ImageFile != "" && r.Image == "":
		return fmt.Errorf("runs: a custom image must name its image")
	}
	if r.Log != nil && !lfs.ValidOID(r.Log.OID) {
		return fmt.Errorf("runs: log %q is not a sha256 object id", r.Log.OID)
	}
	var previousEnd int64
	for i, step := range r.Steps {
		where := fmt.Sprintf("step %d", i+1)
		switch {
		case strings.TrimSpace(step.Name) == "":
			return fmt.Errorf("runs: %s has no name", where)
		case metadata.ValidText(step.Name) != nil:
			return fmt.Errorf("runs: %s name is not one line of text", where)
		case step.Started.IsZero() || step.Finished.IsZero():
			return fmt.Errorf("runs: %s has no start or finish time", where)
		case step.Finished.Before(step.Started):
			return fmt.Errorf("runs: %s finished before it started", where)
		case step.LogOffset < 0 || step.LogSize < 0:
			return fmt.Errorf("runs: %s has a negative log range", where)
		case step.LogSize > 0 && r.Log == nil:
			return fmt.Errorf("runs: %s names log bytes but the record has no log", where)
		case step.LogSize > 0 && step.LogOffset < previousEnd:
			return fmt.Errorf("runs: %s overlaps the step before it", where)
		case step.LogSize > 0 && step.LogOffset+step.LogSize > r.Log.Size:
			return fmt.Errorf("runs: %s log range is past the end of the log", where)
		}
		if step.LogSize > 0 {
			previousEnd = step.LogOffset + step.LogSize
		}
	}
	seen := map[string]bool{}
	for _, a := range r.Artifacts {
		if err := ValidArtifactName(a.Name); err != nil {
			return fmt.Errorf("runs: %w", err)
		}
		if seen[a.Name] {
			return fmt.Errorf("runs: two artifacts are named %q", a.Name)
		}
		seen[a.Name] = true
		if !lfs.ValidOID(a.OID) {
			return fmt.Errorf("runs: artifact %q names %q, which is not a sha256 object id", a.Name, a.OID)
		}
	}
	return nil
}

// Same reports whether two records say the same thing. Commit is excluded: it is
// where the record was found, not part of what it says.
func (r Record) Same(o Record) bool {
	if r.RunID != o.RunID || r.Attempt != o.Attempt || r.Repo != o.Repo || r.Ref != o.Ref ||
		r.SHA != o.SHA || r.Workflow != o.Workflow || r.WorkflowSHA != o.WorkflowSHA ||
		r.Job != o.Job || r.StepsSHA != o.StepsSHA || r.Exit != o.Exit ||
		r.Signer != o.Signer || r.OS != o.OS || r.Arch != o.Arch ||
		r.Image != o.Image || r.ImageFile != o.ImageFile || r.ImageSHA != o.ImageSHA ||
		r.Runtime != o.Runtime || !r.Finished.Equal(o.Finished) {
		return false
	}
	switch {
	case r.Log == nil && o.Log == nil:
	case r.Log == nil || o.Log == nil:
		return false
	case r.Log.OID != o.Log.OID || r.Log.Size != o.Log.Size:
		return false
	}
	if len(r.Steps) != len(o.Steps) {
		return false
	}
	for i := range r.Steps {
		a, b := r.Steps[i], o.Steps[i]
		if a.Name != b.Name || a.Exit != b.Exit || a.LogOffset != b.LogOffset ||
			a.LogSize != b.LogSize || !a.Started.Equal(b.Started) || !a.Finished.Equal(b.Finished) {
			return false
		}
	}
	if len(r.Artifacts) != len(o.Artifacts) {
		return false
	}
	for i := range r.Artifacts {
		if r.Artifacts[i] != o.Artifacts[i] {
			return false
		}
	}
	return true
}

// StatusOf is what an exit code means. A canceled or requeue-failed run has no
// record at all: nothing finished it, so there is nobody to attribute a result to.
func StatusOf(exit int) string {
	if exit == 0 {
		return StatusSuccess
	}
	return StatusFailed
}

// WriteRecord commits one attempt's record, plus whatever else the same push carries
// (a tag's release pointers), and moves the ref.
//
// It is append-only, and idempotent in the one harmless direction: applying the same
// record for an attempt that already has it changes nothing and reports no commit, so
// a retried push after a lost race does not fail on its own earlier success.
func WriteRecord(g *git.Repo, ref string, r Record, author string, add func(map[string][]byte) error) (string, error) {
	files, err := r.Files()
	if err != nil {
		return "", err
	}
	if add != nil {
		if err := add(files); err != nil {
			return "", err
		}
	}
	if existing, err := RecordAt(g, ref, r.RunID, r.Attempt); err == nil && existing != nil {
		if existing.Same(r) {
			return "", nil // already recorded: nothing to say
		}
		return "", fmt.Errorf("runs: %s already has a record for attempt %d; a record is never rewritten",
			r.RunID, r.Attempt)
	}
	msg := fmt.Sprintf("%s: run %s attempt %d: %s", Dir, r.RunID, r.Attempt, StatusOf(r.Exit))
	return git.CommitFiles(g, ref, func(tree map[string][]byte) error {
		for path := range files {
			if _, exists := tree[path]; exists {
				return fmt.Errorf("runs: %s already exists; a record is never rewritten", path)
			}
		}
		for path, content := range files {
			tree[path] = content
		}
		return nil
	}, msg, author)
}

// ReadRecord returns a run's newest recorded attempt, or nil when the run has not
// finished — a queued or running job has no record, because it has not happened yet.
func ReadRecord(g *git.Repo, ref, runID string) (*Record, error) {
	paths, err := recordPaths(g, ref)
	if err != nil {
		return nil, err
	}
	newest := 0
	for k := range paths {
		if k.id == runID && k.attempt > newest {
			newest = k.attempt
		}
	}
	if newest == 0 {
		return nil, nil
	}
	return RecordAt(g, ref, runID, newest)
}

// RecordAt reads one attempt's record out of a tree or ref, or returns nil.
func RecordAt(g *git.Repo, treeish, runID string, attempt int) (*Record, error) {
	paths, err := recordPaths(g, treeish)
	if err != nil {
		return nil, err
	}
	found, ok := paths[recordKey{runID, attempt}]
	if !ok {
		return nil, nil
	}
	return readRecord(g, runID, attempt, found)
}

// Records reads every record on the ref, one per attempt, oldest run first. It is how
// the finished half of the queue is rebuilt, so it never trusts a file it can parse
// only partly: a record that does not validate is reported, not skipped, because a
// half-read history is worse than a refused rebuild.
//
// There is nothing to re-verify: a record is attributable because `pre-receive` refused
// any push that did not come from the account it names, and that decision is in the push
// log, not in the object. A rebuild therefore restores history without asking anybody's
// permission, which is the property the finished half of the queue depends on.
func Records(g *git.Repo, ref string) ([]Record, error) {
	paths, err := recordPaths(g, ref)
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(paths))
	for k, found := range paths {
		rec, err := readRecord(g, k.id, k.attempt, found)
		if err != nil {
			return nil, fmt.Errorf("runs: %s/%d: %w", k.id, k.attempt, err)
		}
		out = append(out, *rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RunID != out[j].RunID {
			return out[i].RunID < out[j].RunID
		}
		return out[i].Attempt < out[j].Attempt
	})
	return out, nil
}

type recordKey struct {
	id      string
	attempt int
}

// recordFiles is one attempt as found in a tree: blob ids by path, plus the commit
// that last touched them — the one whose signature covers the bytes at the tip.
type recordFiles struct {
	blobs  map[string]string
	commit string
}

// recordPaths groups every record path under Dir by (run id, attempt), and names the
// commit that added each one. A path that is not shaped like a record is left out
// here and reported by CheckPush, which is the only caller that sees a push's own
// paths.
func recordPaths(g *git.Repo, treeish string) (map[recordKey]recordFiles, error) {
	tip, err := g.RevParseRaw(treeish)
	if err != nil {
		return nil, err
	}
	if tip == "" {
		return map[recordKey]recordFiles{}, nil
	}
	blobs, err := g.LsTreeR(tip)
	if err != nil {
		return nil, err
	}
	touched, err := g.LastTouchedByPath(tip, Dir)
	if err != nil {
		return nil, err
	}
	out := map[recordKey]recordFiles{}
	for _, e := range blobs {
		if !strings.HasPrefix(e.Name, Dir+"/") {
			continue
		}
		runID, attempt, rest, ok := splitRecordPath(e.Name)
		if !ok {
			continue
		}
		k := recordKey{runID, attempt}
		found, ok := out[k]
		if !ok {
			found = recordFiles{blobs: map[string]string{}, commit: touched[e.Name]}
		}
		found.blobs[rest] = e.SHA
		out[k] = found
	}
	return out, nil
}

// readRecord assembles one attempt from the files gathered for it.
func readRecord(g *git.Repo, runID string, attempt int, found recordFiles) (*Record, error) {
	read := func(name string) ([]byte, error) {
		sha, ok := found.blobs[name]
		if !ok {
			return nil, nil
		}
		return g.BlobBySHA(sha)
	}
	raw, err := read(recordFile)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, fmt.Errorf("no %s file", recordFile)
	}
	head, body, err := metadata.Split(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", recordFile, err)
	}
	if strings.TrimSpace(body) != "" {
		return nil, fmt.Errorf("%s: a record has no body", recordFile)
	}
	var doc struct {
		Run         string `yaml:"run"`
		Repo        string `yaml:"repo"`
		Ref         string `yaml:"ref"`
		SHA         string `yaml:"sha"`
		Workflow    string `yaml:"workflow"`
		WorkflowSHA string `yaml:"workflow_sha"`
		Job         string `yaml:"job"`
		StepsSHA    string `yaml:"steps_sha"`
		Exit        int    `yaml:"exit"`
		Finished    string `yaml:"finished"`
		Signer      string `yaml:"signer"`
		OS          string `yaml:"os"`
		Arch        string `yaml:"arch"`
		Image       string `yaml:"image"`
		ImageFile   string `yaml:"image_file"`
		ImageSHA    string `yaml:"image_sha"`
		Runtime     string `yaml:"runtime"`
	}
	if err := metadata.Decode(head, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", recordFile, err)
	}
	finished, err := time.Parse(time.RFC3339, doc.Finished)
	if err != nil {
		return nil, fmt.Errorf("%s: finished: %w", recordFile, err)
	}
	if doc.Run != runID {
		return nil, fmt.Errorf("%s names run %q but lives under %q", recordFile, doc.Run, runID)
	}
	rec := &Record{
		RunID: runID, Attempt: attempt, Repo: doc.Repo, Ref: doc.Ref, SHA: doc.SHA,
		Workflow: doc.Workflow, WorkflowSHA: doc.WorkflowSHA, Job: doc.Job,
		StepsSHA: doc.StepsSHA, Exit: doc.Exit, Finished: finished,
		Signer: doc.Signer, OS: doc.OS, Arch: doc.Arch,
		Image: doc.Image, ImageFile: doc.ImageFile, ImageSHA: doc.ImageSHA,
		Runtime: doc.Runtime, Commit: found.commit,
	}
	log, err := read(logFile)
	if err != nil {
		return nil, err
	}
	if log != nil {
		p, ok := lfs.ParsePointer(log)
		if !ok {
			return nil, fmt.Errorf("%s is not an LFS pointer", logFile)
		}
		rec.Log = &p
	}
	type indexedStep struct {
		index int
		sha   string
	}
	var stepBlobs []indexedStep
	for rest, sha := range found.blobs {
		name, ok := strings.CutPrefix(rest, stepsDir+"/")
		if !ok {
			continue
		}
		number, ok := strings.CutSuffix(name, ".md")
		if !ok {
			return nil, fmt.Errorf("%s/%s is not a step file", stepsDir, name)
		}
		index, err := strconv.Atoi(number)
		if err != nil || index < 1 {
			return nil, fmt.Errorf("%s/%s is not a step number", stepsDir, name)
		}
		stepBlobs = append(stepBlobs, indexedStep{index: index, sha: sha})
	}
	sort.Slice(stepBlobs, func(i, j int) bool { return stepBlobs[i].index < stepBlobs[j].index })
	for i, foundStep := range stepBlobs {
		if foundStep.index != i+1 {
			return nil, fmt.Errorf("%s: step numbers must run from 1 without gaps", stepsDir)
		}
		blob, err := g.BlobBySHA(foundStep.sha)
		if err != nil {
			return nil, err
		}
		head, body, err := metadata.Split(blob)
		if err != nil {
			return nil, fmt.Errorf("%s/%d.md: %w", stepsDir, foundStep.index, err)
		}
		if strings.TrimSpace(body) != "" {
			return nil, fmt.Errorf("%s/%d.md: a step file has no body", stepsDir, foundStep.index)
		}
		var doc struct {
			Name      string `yaml:"name"`
			Started   string `yaml:"started"`
			Finished  string `yaml:"finished"`
			Exit      int    `yaml:"exit"`
			LogOffset int64  `yaml:"log_offset"`
			LogSize   int64  `yaml:"log_size"`
		}
		if err := metadata.Decode(head, &doc); err != nil {
			return nil, fmt.Errorf("%s/%d.md: %w", stepsDir, foundStep.index, err)
		}
		started, err := time.Parse(time.RFC3339Nano, doc.Started)
		if err != nil {
			return nil, fmt.Errorf("%s/%d.md: started: %w", stepsDir, foundStep.index, err)
		}
		finished, err := time.Parse(time.RFC3339Nano, doc.Finished)
		if err != nil {
			return nil, fmt.Errorf("%s/%d.md: finished: %w", stepsDir, foundStep.index, err)
		}
		rec.Steps = append(rec.Steps, StepResult{
			Name: doc.Name, Started: started, Finished: finished, Exit: doc.Exit,
			LogOffset: doc.LogOffset, LogSize: doc.LogSize,
		})
	}
	for rest, sha := range found.blobs {
		name, ok := strings.CutPrefix(rest, artifactsDir+"/")
		if !ok {
			continue
		}
		blob, err := g.BlobBySHA(sha)
		if err != nil {
			return nil, err
		}
		p, ok := lfs.ParsePointer(blob)
		if !ok {
			return nil, fmt.Errorf("%s/%s is not an LFS pointer", artifactsDir, name)
		}
		rec.Artifacts = append(rec.Artifacts, Artifact{Name: name, OID: p.OID, Size: p.Size})
	}
	sort.Slice(rec.Artifacts, func(i, j int) bool { return rec.Artifacts[i].Name < rec.Artifacts[j].Name })
	if err := rec.Validate(); err != nil {
		return nil, err
	}
	return rec, nil
}

// splitRecordPath takes "runs/<id>/<attempt>/<rest>" apart. Anything else under
// runs/ is not a record path and is left for CheckPush to complain about.
func splitRecordPath(name string) (runID string, attempt int, rest string, ok bool) {
	trimmed := strings.TrimPrefix(name, Dir+"/")
	parts := strings.SplitN(trimmed, "/", 3)
	if len(parts) != 3 {
		return "", 0, "", false
	}
	n, err := strconv.Atoi(parts[1])
	if err != nil || n < 1 {
		return "", 0, "", false
	}
	if !id.Valid(parts[0]) {
		return "", 0, "", false
	}
	return parts[0], n, parts[2], true
}

// PathChange is one run-record path a push adds, changes or deletes.
type PathChange struct {
	Path string
	// Status is git's: "A" added, "M" modified, "D" deleted.
	Status string
}

// RecordChanges lists the record paths a push touches.
func RecordChanges(g *git.Repo, old, new string) ([]PathChange, error) {
	if new == "" || new == git.ZeroSHA {
		return nil, nil // deleting the metadata branch is a separate question
	}
	if old == "" || old == git.ZeroSHA {
		blobs, err := g.LsTreeR(new)
		if err != nil {
			return nil, err
		}
		var out []PathChange
		for _, b := range blobs {
			if strings.HasPrefix(b.Name, Dir+"/") {
				out = append(out, PathChange{Path: b.Name, Status: "A"})
			}
		}
		return out, nil
	}
	status, err := g.DiffStatus(old, new)
	if err != nil {
		return nil, err
	}
	var out []PathChange
	for path, st := range status {
		if strings.HasPrefix(path, Dir+"/") {
			out = append(out, PathChange{Path: path, Status: st})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// CheckPush reports what is wrong with a push that touches the records, and returns
// the records it adds so the caller can check who may have written them. A record is
// append-only: an addition must be well formed, and a change or a deletion is a
// rewrite of evidence. Permission and signature checks stay with the caller, which
// has the roster, the ACL and the queue.
func CheckPush(g *git.Repo, old, new string) (added []Record, problems []string, err error) {
	changes, err := RecordChanges(g, old, new)
	if err != nil {
		return nil, nil, err
	}
	seen := map[recordKey]bool{}
	for _, ch := range changes {
		runID, attempt, _, ok := splitRecordPath(ch.Path)
		if !ok {
			problems = append(problems, fmt.Sprintf(
				"%s: a run record lives at %s/<run id>/<attempt>/{record.md,log,steps/…,artifacts/…}",
				ch.Path, Dir))
			continue
		}
		if ch.Status != "A" {
			problems = append(problems, fmt.Sprintf(
				"%s: a run record is never rewritten or deleted; a new result gets a new attempt",
				ch.Path))
			continue
		}
		// Adding a step file or an artifact pointer to an attempt that already has a
		// record would change what the signed commit said without changing the commit.
		// The record is append-only at the attempt boundary, not merely at record.md.
		if old != "" && old != git.ZeroSHA {
			if existing, err := RecordAt(g, old, runID, attempt); err == nil && existing != nil {
				problems = append(problems, fmt.Sprintf(
					"%s: %s already has a record; a run record is never rewritten or deleted",
					ch.Path, RecordPath(runID, attempt)))
				continue
			}
		}
		k := recordKey{runID, attempt}
		if seen[k] {
			continue
		}
		seen[k] = true
		rec, err := RecordAt(g, new, runID, attempt)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", RecordPath(runID, attempt), err))
			continue
		}
		if rec == nil {
			problems = append(problems, fmt.Sprintf("%s: the record is incomplete", RecordPath(runID, attempt)))
			continue
		}
		added = append(added, *rec)
	}
	return added, problems, nil
}
