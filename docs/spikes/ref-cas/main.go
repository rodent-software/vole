// Spike A: measure the throughput of writing forge metadata as commits on
// sidecar refs, using git compare-and-swap ref updates.
//
// Every mode stores entity files in a tree, one commit per write (or per
// batch), and moves the ref with `git update-ref <ref> <new> <old>` so a
// lost race is detected rather than clobbering.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const zeroSHA = "0000000000000000000000000000000000000000"

type repo struct {
	dir string
	env []string
}

func newRepo(dir string) (*repo, error) {
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	cmd := exec.Command("git", "init", "--bare", "-q", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("git init: %w: %s", err, out)
	}
	return &repo{dir: dir, env: append(os.Environ(),
		"GIT_DIR="+dir,
		"GIT_AUTHOR_NAME=spike", "GIT_AUTHOR_EMAIL=spike@example.com",
		"GIT_COMMITTER_NAME=spike", "GIT_COMMITTER_EMAIL=spike@example.com",
	)}, nil
}

func (r *repo) run(stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Env = r.env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// revParse returns the commit the ref points at, or "" if it does not exist.
func (r *repo) revParse(ref string) (string, error) {
	out, err := r.run(nil, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", nil // missing ref is not an error for us
	}
	return strings.TrimSpace(string(out)), nil
}

type entry struct {
	mode, typ, sha, name string
}

func (r *repo) treeEntries(commit string) ([]entry, error) {
	if commit == "" {
		return nil, nil
	}
	out, err := r.run(nil, "ls-tree", "-z", commit)
	if err != nil {
		return nil, err
	}
	var es []entry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		// <mode> SP <type> SP <sha> TAB <name>
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("bad ls-tree record %q", rec)
		}
		f := strings.Fields(string(rec[:tab]))
		if len(f) != 3 {
			return nil, fmt.Errorf("bad ls-tree fields %q", rec)
		}
		es = append(es, entry{f[0], f[1], f[2], string(rec[tab+1:])})
	}
	return es, nil
}

func (r *repo) hashBlob(payload []byte) (string, error) {
	out, err := r.run(payload, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *repo) hashBlobs(paths []string) ([]string, error) {
	in := []byte(strings.Join(paths, "\n") + "\n")
	out, err := r.run(in, "hash-object", "-w", "--stdin-paths")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

func (r *repo) mkTree(es []entry) (string, error) {
	sort.Slice(es, func(i, j int) bool { return es[i].name < es[j].name })
	var buf bytes.Buffer
	for _, e := range es {
		fmt.Fprintf(&buf, "%s %s %s\t%s\x00", e.mode, e.typ, e.sha, e.name)
	}
	out, err := r.run(buf.Bytes(), "mktree", "-z")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *repo) commitTree(tree, parent, msg string) (string, error) {
	args := []string{"commit-tree", tree}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	out, err := r.run([]byte(msg), args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// casRef moves ref from old to new. Returns false if another writer won.
func (r *repo) casRef(ref, new, old string) (bool, error) {
	if old == "" {
		old = zeroSHA
	}
	_, err := r.run(nil, "update-ref", ref, new, old)
	if err == nil {
		return true, nil
	}
	if strings.Contains(err.Error(), "cannot lock ref") ||
		strings.Contains(err.Error(), "is at") ||
		strings.Contains(err.Error(), "unable to resolve") {
		return false, nil
	}
	return false, err
}

type stats struct {
	mode         string
	commits      int64
	entities     int64
	elapsed      time.Duration
	retries      int64
	failures     int64
	latencyNanos []int64
}

func (s *stats) report() map[string]any {
	sort.Slice(s.latencyNanos, func(i, j int) bool { return s.latencyNanos[i] < s.latencyNanos[j] })
	p := func(q float64) float64 {
		if len(s.latencyNanos) == 0 {
			return 0
		}
		i := int(q * float64(len(s.latencyNanos)-1))
		return float64(s.latencyNanos[i]) / 1e6
	}
	return map[string]any{
		"mode":               s.mode,
		"entities":           s.entities,
		"commits":            s.commits,
		"elapsed_s":          s.elapsed.Seconds(),
		"entities_per_sec":   float64(s.entities) / s.elapsed.Seconds(),
		"commits_per_sec":    float64(s.commits) / s.elapsed.Seconds(),
		"cas_retries":        s.retries,
		"failures":           s.failures,
		"retries_per_entity": float64(s.retries) / float64(max64(s.entities, 1)),
		"write_p50_ms":       p(0.50),
		"write_p95_ms":       p(0.95),
		"write_p99_ms":       p(0.99),
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

type entity struct {
	id      string
	payload []byte
	shard   int
}

func refFor(shards int, shard int) string {
	if shards <= 1 {
		return "refs/vole/issues/0"
	}
	return fmt.Sprintf("refs/vole/issues/%03d", shard)
}

func shardOf(id string, shards int) int {
	if shards <= 1 {
		return 0
	}
	// FNV-1a, matching the sharding scheme the roadmap proposes.
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	return int(h % uint32(shards))
}

// writeOne is the honest per-entity path: build (or update) the shard tree,
// commit, and CAS the ref. Retries on a lost race.
func (r *repo) writeOne(e entity, shards int, maxRetries int, retries *int64, failures *int64) (time.Duration, bool) {
	start := time.Now()
	ref := refFor(shards, e.shard)
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			atomic.AddInt64(retries, 1)
			time.Sleep(time.Duration(rand.Intn(200)+50) * time.Microsecond)
		}
		old, err := r.revParse(ref)
		if err != nil {
			atomic.AddInt64(failures, 1)
			return time.Since(start), false
		}
		es, err := r.treeEntries(old)
		if err != nil {
			atomic.AddInt64(failures, 1)
			return time.Since(start), false
		}
		blob, err := r.hashBlob(e.payload)
		if err != nil {
			atomic.AddInt64(failures, 1)
			return time.Since(start), false
		}
		es = upsert(es, entry{"100644", "blob", blob, e.id + ".json"})
		tree, err := r.mkTree(es)
		if err != nil {
			atomic.AddInt64(failures, 1)
			return time.Since(start), false
		}
		commit, err := r.commitTree(tree, old, "issue "+e.id)
		if err != nil {
			atomic.AddInt64(failures, 1)
			return time.Since(start), false
		}
		ok, err := r.casRef(ref, commit, old)
		if err != nil {
			atomic.AddInt64(failures, 1)
			return time.Since(start), false
		}
		if ok {
			return time.Since(start), true
		}
	}
	atomic.AddInt64(failures, 1)
	return time.Since(start), false
}

func upsert(es []entry, add entry) []entry {
	for i := range es {
		if es[i].name == add.name {
			es[i] = add
			return es
		}
	}
	return append(es, add)
}

// runNaive: N writers, no batching, one commit per entity.
func runNaive(r *repo, name string, shards, writers, n, maxRetries int, tmp string) *stats {
	st := &stats{mode: name}
	jobs := make(chan entity, 256)
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := time.Now()
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for e := range jobs {
				d, ok := r.writeOne(e, shards, maxRetries, &st.retries, &st.failures)
				mu.Lock()
				st.latencyNanos = append(st.latencyNanos, d.Nanoseconds())
				mu.Unlock()
				if ok {
					atomic.AddInt64(&st.entities, 1)
					atomic.AddInt64(&st.commits, 1)
				}
			}
		}()
	}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%06d", i)
		jobs <- entity{id: id, payload: payloadFor(id), shard: shardOf(id, shards)}
	}
	close(jobs)
	wg.Wait()
	st.elapsed = time.Since(start)
	return st
}

// batcher commits a group of entities per shard in one commit.
func runBatched(r *repo, name string, shards, batchers, n, batchSize int, maxRetries int) *stats {
	st := &stats{mode: name}
	jobs := make(chan entity, 1024)
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := time.Now()

	// A batcher must only ever consume work it owns. Routing happens once, in
	// the dispatcher, so no batcher can swallow an entity belonging to a peer
	// that has already exited.
	owned := make([]chan entity, batchers)
	for i := range owned {
		owned[i] = make(chan entity, 1024)
	}

	for b := 0; b < batchers; b++ {
		wg.Add(1)
		go func(b int) {
			defer wg.Done()
			pending := map[int][]entity{}
			flush := func(shard int, final bool) {
				batch := pending[shard]
				delete(pending, shard)
				if len(batch) == 0 {
					return
				}
				t0 := time.Now()
				if ok := commitBatch(r, shards, shard, batch, maxRetries, &st.retries); ok {
					d := time.Since(t0)
					atomic.AddInt64(&st.commits, 1)
					atomic.AddInt64(&st.entities, int64(len(batch)))
					mu.Lock()
					st.latencyNanos = append(st.latencyNanos, d.Nanoseconds())
					mu.Unlock()
				} else {
					atomic.AddInt64(&st.failures, int64(len(batch)))
				}
			}
			tick := time.NewTicker(100 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case e, ok := <-owned[b]:
					if !ok {
						for s := range pending {
							flush(s, true)
						}
						return
					}
					pending[e.shard] = append(pending[e.shard], e)
					if len(pending[e.shard]) >= batchSize {
						flush(e.shard, false)
					}
				case <-tick.C:
					for s := range pending {
						flush(s, false)
					}
				}
			}
		}(b)
	}

	go func() {
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("%06d", i)
			shard := shardOf(id, shards)
			jobs <- entity{id: id, payload: payloadFor(id), shard: shard}
		}
		close(jobs)
	}()

	// Dispatcher: single reader, deterministic ownership.
	dispatched := int64(0)
	for e := range jobs {
		owner := e.shard % batchers
		if shards <= 1 {
			owner = 0
		}
		owned[owner] <- e
		dispatched++
	}
	for i := range owned {
		close(owned[i])
	}
	wg.Wait()
	st.elapsed = time.Since(start)
	if dispatched != int64(n) {
		st.failures += int64(n) - dispatched
	}
	return st
}

func ownsShard(shard, b, batchers, shards int) bool {
	if shards <= 1 {
		return b == 0
	}
	return shard%batchers == b
}

// commitBatch writes K entities into one tree update + one commit + one CAS.
func commitBatch(r *repo, shards, shard int, batch []entity, maxRetries int, retries *int64) bool {
	ref := refFor(shards, shard)
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("vole-spike-a-%d-%d", os.Getpid(), rand.Int63()))
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return false
	}
	defer os.RemoveAll(tmp)

	paths := make([]string, len(batch))
	for i, e := range batch {
		p := filepath.Join(tmp, e.id+".json")
		if err := os.WriteFile(p, e.payload, 0o644); err != nil {
			return false
		}
		paths[i] = p
	}
	blobs, err := r.hashBlobs(paths)
	if err != nil || len(blobs) != len(batch) {
		return false
	}
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			atomic.AddInt64(retries, 1)
			time.Sleep(time.Duration(rand.Intn(200)+50) * time.Microsecond)
		}
		old, _ := r.revParse(ref)
		es, err := r.treeEntries(old)
		if err != nil {
			return false
		}
		for i, e := range batch {
			es = upsert(es, entry{"100644", "blob", blobs[i], e.id + ".json"})
		}
		tree, err := r.mkTree(es)
		if err != nil {
			return false
		}
		commit, err := r.commitTree(tree, old, fmt.Sprintf("batch of %d", len(batch)))
		if err != nil {
			return false
		}
		ok, err := r.casRef(ref, commit, old)
		if err != nil {
			return false
		}
		if ok {
			return true
		}
	}
	return false
}

// countEntities walks every metadata ref and counts tree entries, so the
// harness can prove no write was silently dropped.
func countEntities(r *repo, shards int) (int64, error) {
	var refs []string
	if shards <= 1 {
		refs = []string{refFor(1, 0)}
	} else {
		for i := 0; i < shards; i++ {
			refs = append(refs, refFor(shards, i))
		}
	}
	var total int64
	for _, ref := range refs {
		c, err := r.revParse(ref)
		if err != nil || c == "" {
			continue
		}
		es, err := r.treeEntries(c)
		if err != nil {
			return 0, err
		}
		total += int64(len(es))
	}
	return total, nil
}

func payloadFor(id string) []byte {
	b, _ := json.Marshal(map[string]any{
		"id":      id,
		"title":   "issue " + id,
		"body":    strings.Repeat("x", 400),
		"state":   "open",
		"created": "2026-10-22T00:00:00Z",
	})
	return b
}

// spawnCost measures the fixed cost of invoking git, which bounds every
// per-commit design.
func spawnCost(r *repo, n int) float64 {
	start := time.Now()
	for i := 0; i < n; i++ {
		if _, err := r.run(nil, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
			// HEAD does not exist in a fresh bare repo; rev-parse still exits fast.
			_ = err
		}
	}
	return time.Since(start).Seconds() / float64(n) * 1000 // ms
}

func main() {
	n := flag.Int("n", 500, "entities per mode")
	writers := flag.Int("writers", 32, "concurrent writers")
	maxRetries := flag.Int("retries", 200, "max CAS retries per write")
	batchSize := flag.Int("batch", 64, "entities per commit in batched modes")
	modes := flag.String("modes", "shared-naive,sharded-naive,shared-batched,sharded-batched", "comma separated")
	flag.Parse()

	root, err := os.MkdirTemp("", "vole-spike-a-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)

	results := []map[string]any{}

	r1, err := newRepo(filepath.Join(root, "repo"))
	if err != nil {
		panic(err)
	}
	results = append(results, map[string]any{
		"mode":         "git-spawn-cost",
		"ms_per_spawn": spawnCost(r1, 200),
		"note":         "fixed cost of one git invocation; every per-commit design pays 5-6 of these",
	})

	for _, m := range strings.Split(*modes, ",") {
		r, err := newRepo(filepath.Join(root, strings.ReplaceAll(m, "/", "-")))
		if err != nil {
			panic(err)
		}
		var st *stats
		shardCount := 1
		switch m {
		case "shared-naive":
			st = runNaive(r, m, 1, *writers, *n, *maxRetries, root)
		case "sharded-naive":
			shardCount = 256
			st = runNaive(r, m, 256, *writers, *n, *maxRetries, root)
		case "shared-batched":
			st = runBatched(r, m, 1, 1, *n, *batchSize, *maxRetries)
		case "sharded-batched":
			shardCount = 256
			st = runBatched(r, m, 256, 8, *n, *batchSize, *maxRetries)
		default:
			panic("unknown mode " + m)
		}
		rep := st.report()
		got, err := countEntities(r, shardCount)
		if err != nil {
			panic(err)
		}
		rep["shards"] = shardCount
		rep["entities_in_refs"] = got
		rep["lost_writes"] = int64(*n) - got
		results = append(results, rep)
	}

	out, _ := json.MarshalIndent(results, "", "  ")
	fmt.Println(string(out))
	os.WriteFile(filepath.Join(root, "results.json"), out, 0o644)
}
