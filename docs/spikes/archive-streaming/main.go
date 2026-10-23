// Spike D — streaming release archives out of git.
//
// The question: can a release tarball be generated per request from a tag
// instead of being stored, and what does that cost in latency, CPU and memory?
//
// Nothing here ships. It exists to be re-run.
//
//	go run . -build-fixture /tmp/fix -files 20000 -dirs 200 -filekib 1 -binarymb 2
//	go run . -repo /tmp/fix -rev HEAD
//	go run . -repo /home/keenan/Projects/nasdf/defradb -rev HEAD
package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type config struct {
	name   string
	args   []string // extra `git -c` arguments
	format string
}

func configs(withZstd bool) []config {
	cs := []config{
		{name: "tar", format: "tar"},
		{name: "tar.gz (default)", format: "tar.gz"},
		{name: "tar.gz (level 1)", args: []string{"-c", "core.compression=1"}, format: "tar.gz"},
		{name: "tar.gz (level 9)", args: []string{"-c", "core.compression=9"}, format: "tar.gz"},
	}
	if withZstd {
		cs = append(cs, config{
			name:   "tar.zst (zstd -3)",
			args:   []string{"-c", "tar.zst.command=zstd -3 -c"},
			format: "zst",
		})
	}
	return cs
}

type result struct {
	cfg     config
	bytes   int64
	elapsed time.Duration
	ttfb    time.Duration
	rssKiB  int64
	sha     string
}

func runArchive(repo, rev string, cfg config) (result, error) {
	r := result{cfg: cfg}
	args := append([]string{"-C", repo}, cfg.args...)
	args = append(args, "archive", "--format="+cfg.format, rev)
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return r, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return r, err
	}
	h := sha256.New()
	tw := &timedWriter{h: h, start: start}
	if _, err := io.Copy(tw, stdout); err != nil {
		return r, fmt.Errorf("%s: read: %w (%s)", cfg.name, err, stderr.String())
	}
	if err := cmd.Wait(); err != nil {
		return r, fmt.Errorf("%s: %w: %s", cfg.name, err, stderr.String())
	}
	r.elapsed = time.Since(start)
	r.bytes = tw.n
	r.ttfb = tw.first
	r.sha = hex.EncodeToString(h.Sum(nil))
	if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		r.rssKiB = ru.Maxrss // KiB on Linux
	}
	return r, nil
}

// timedWriter records when the first byte arrived and hashes everything.
type timedWriter struct {
	h     hash.Hash
	start time.Time
	first time.Duration
	n     int64
}

func (w *timedWriter) Write(p []byte) (int, error) {
	if w.first == 0 && len(p) > 0 {
		w.first = time.Since(w.start)
	}
	w.h.Write(p)
	w.n += int64(len(p))
	return len(p), nil
}

func mib(b int64) float64 { return float64(b) / (1 << 20) }

func rate(r result) float64 {
	if r.elapsed == 0 {
		return 0
	}
	return mib(r.bytes) / r.elapsed.Seconds()
}

// ---------------------------------------------------------------------------
// verification: the archive must contain the bytes the tree says it contains.

// treeEntries maps path -> blob sha for every regular file at rev.
func treeEntries(repo, rev string) (map[string]string, int64, error) {
	out, err := exec.Command("git", "-C", repo, "ls-tree", "-r", "-l", rev).Output()
	if err != nil {
		return nil, 0, fmt.Errorf("ls-tree: %w", err)
	}
	m := map[string]string{}
	var total int64
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		meta, path, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta)
		if len(f) < 4 || f[1] != "blob" {
			continue
		}
		var size int64
		fmt.Sscan(f[3], &size)
		m[path] = f[2]
		total += size
	}
	return m, total, nil
}

func objectFormat(repo string) string {
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--show-object-format").Output()
	if err != nil {
		return "sha1"
	}
	return strings.TrimSpace(string(out))
}

type verifyStats struct {
	Files       int
	Matched     int
	Missing     int // in the tar, not in ls-tree
	Mismatched  []string
	TarBytes    int64
	ContentByte int64
}

// verifyTar parses a plain tar stream and checks every regular file's content
// against the blob id ls-tree reports for that path. A tarball that streams
// fast but contains the wrong bytes is not an answer to the question.
func verifyTar(repo, rev string) (verifyStats, error) {
	var st verifyStats
	want, _, err := treeEntries(repo, rev)
	if err != nil {
		return st, err
	}
	algo := objectFormat(repo)
	cmd := exec.Command("git", "-C", repo, "archive", "--format=tar", rev)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return st, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return st, err
	}
	cr := &countReader{r: stdout}
	tr := tar.NewReader(cr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return st, fmt.Errorf("tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		path := strings.TrimPrefix(hdr.Name, "./")
		var h hash.Hash
		if algo == "sha256" {
			h = sha256.New()
		} else {
			h = sha1.New()
		}
		// A git object id is over "<type> <len>\x00" + content.
		fmt.Fprintf(h, "blob %d\x00", hdr.Size)
		n, err := io.Copy(h, tr)
		if err != nil {
			return st, fmt.Errorf("tar body %s: %w", path, err)
		}
		st.Files++
		st.ContentByte += n
		wantOID, ok := want[path]
		if !ok {
			st.Missing++
			continue
		}
		if n == hdr.Size && hex.EncodeToString(h.Sum(nil)) == wantOID {
			st.Matched++
		} else {
			st.Mismatched = append(st.Mismatched, path)
		}
	}
	if err := cmd.Wait(); err != nil {
		return st, err
	}
	st.TarBytes = cr.n
	return st, nil
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// ---------------------------------------------------------------------------

func determinism(repo, rev string, cfg config, runs int) (string, bool, error) {
	var first string
	same := true
	for i := 0; i < runs; i++ {
		r, err := runArchive(repo, rev, cfg)
		if err != nil {
			return "", false, err
		}
		if i == 0 {
			first = r.sha
			continue
		}
		if r.sha != first {
			same = false
		}
	}
	return first, same, nil
}

// cloneTo makes a fresh clone so archive output can be compared across repos
// with identical content but different pack layouts.
func cloneTo(repo, dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	cmd := exec.Command("git", "clone", "-q", "--no-hardlinks", repo, dir)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func concurrency(repo, rev string, cfg config, levels []int, runs int) map[int]float64 {
	out := map[int]float64{}
	for _, c := range levels {
		var best float64
		for i := 0; i < runs; i++ {
			var wg sync.WaitGroup
			errs := make([]error, c)
			start := time.Now()
			for j := 0; j < c; j++ {
				wg.Add(1)
				go func(j int) {
					defer wg.Done()
					_, errs[j] = runArchive(repo, rev, cfg)
				}(j)
			}
			wg.Wait()
			el := time.Since(start)
			var bad error
			for _, e := range errs {
				if e != nil {
					bad = e
				}
			}
			if bad != nil {
				fmt.Fprintf(os.Stderr, "concurrency %d: %v\n", c, bad)
				continue
			}
			// One archive's bytes per worker, divided by the wall time all of
			// them took: aggregate streaming throughput.
			r, _ := runArchive(repo, rev, cfg)
			v := mib(r.bytes) * float64(c) / el.Seconds()
			if v > best {
				best = v
			}
		}
		out[c] = best
	}
	return out
}

// ---------------------------------------------------------------------------
// fixture: a repo with many files and some incompressible weight, so the
// metadata cost and the byte cost can be told apart.

func buildFixture(dir string, files, dirs, fileKiB, binaryMiB int) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	run := func(args ...string) error {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}
	if err := run("init", "-q", "-b", "main"); err != nil {
		return err
	}
	unit := "the quick brown fox jumps over the lazy dog\n"
	line := strings.Repeat(unit, (fileKiB*1024)/len(unit)+1)[:fileKiB*1024]
	perDir := files / dirs
	if perDir == 0 {
		perDir = 1
	}
	start := time.Now()
	for d := 0; d < dirs; d++ {
		dd := filepath.Join(dir, fmt.Sprintf("dir-%03d", d))
		if err := os.MkdirAll(dd, 0o755); err != nil {
			return err
		}
		for f := 0; f < perDir; f++ {
			body := fmt.Sprintf("file %d/%d\n%s", d, f, line)
			if err := os.WriteFile(filepath.Join(dd, fmt.Sprintf("file-%05d.txt", f)), []byte(body), 0o644); err != nil {
				return err
			}
		}
	}
	if binaryMiB <= 0 {
		// text-only fixture: compression is the interesting cost
	} else {
		bin := filepath.Join(dir, "assets")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			return err
		}
		buf := make([]byte, binaryMiB<<20)
		for i := 0; i < len(buf); i += 8 { // cheap non-repeating fill
			x := uint64(i)*0x9E3779B97F4A7C15 + 12345
			for j := 0; j < 8 && i+j < len(buf); j++ {
				buf[i+j] = byte(x >> (8 * j))
			}
		}
		for b := 0; b < 40; b++ {
			if err := os.WriteFile(filepath.Join(bin, fmt.Sprintf("asset-%02d.bin", b)), buf, 0o644); err != nil {
				return err
			}
		}
	}
	fmt.Printf("wrote %d files + 40 binaries in %s\n", dirs*perDir, time.Since(start).Round(time.Millisecond))
	if err := run("add", "-A"); err != nil {
		return err
	}
	return run("-c", "user.email=spike@example.com", "-c", "user.name=spike",
		"commit", "-qm", "fixture")
}

func haveZstd() bool {
	_, err := exec.LookPath("zstd")
	return err == nil
}

func main() {
	var (
		repo      = flag.String("repo", "", "repository to archive")
		rev       = flag.String("rev", "HEAD", "revision to archive")
		runs      = flag.Int("runs", 3, "serially timed runs per configuration (min is reported)")
		levels    = flag.String("conc", "1,4,8", "concurrency levels for aggregate throughput")
		doVerify  = flag.Bool("verify", true, "parse the tar and compare to ls-tree")
		buildDir  = flag.String("build-fixture", "", "build a fixture repo at this path and exit")
		files     = flag.Int("files", 20000, "fixture: number of text files")
		dirs      = flag.Int("dirs", 200, "fixture: number of directories")
		fileKiB   = flag.Int("filekib", 1, "fixture: size of each text file in KiB")
		binaryMiB = flag.Int("binarymb", 2, "fixture: size of each of the 40 binary files in MiB")
		cloneDir  = flag.String("clone-to", "", "if set, also archive from a fresh clone at this path")
	)
	flag.Parse()

	if *buildDir != "" {
		if err := buildFixture(*buildDir, *files, *dirs, *fileKiB, *binaryMiB); err != nil {
			fmt.Fprintln(os.Stderr, "fixture:", err)
			os.Exit(1)
		}
		fmt.Println("ok")
		return
	}
	if *repo == "" {
		fmt.Fprintln(os.Stderr, "need -repo or -build-fixture")
		flag.Usage()
		os.Exit(2)
	}

	tree, total, err := treeEntries(*repo, *rev)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("repo=%s rev=%s files=%d tree=%.1f MiB zstd=%v\n\n", *repo, *rev, len(tree), mib(total), haveZstd())

	if *doVerify {
		st, err := verifyTar(*repo, *rev)
		if err != nil {
			fmt.Fprintln(os.Stderr, "verify:", err)
		} else {
			fmt.Printf("verify: %d regular files in tar, %d matched ls-tree, %d not in tree, %d mismatched, tar=%.1f MiB content=%.1f MiB\n\n",
				st.Files, st.Matched, st.Missing, len(st.Mismatched), mib(st.TarBytes), mib(st.ContentByte))
			for i, p := range st.Mismatched {
				if i > 5 {
					break
				}
				fmt.Println("  mismatch:", p)
			}
		}
	}

	fmt.Println("| Configuration | MiB/s | wall s | out MiB | peak RSS MiB | TTFB ms |")
	fmt.Println("|---|---|---|---|---|---|")
	for _, cfg := range configs(haveZstd()) {
		best := result{elapsed: time.Duration(1 << 62)}
		for i := 0; i < *runs; i++ {
			r, err := runArchive(*repo, *rev, cfg)
			if err != nil {
				fmt.Printf("| %s | error | | | | |\n", cfg.name)
				fmt.Fprintln(os.Stderr, err)
				best.elapsed = 0
				break
			}
			if r.elapsed < best.elapsed {
				best = r
			}
		}
		if best.elapsed == 0 {
			continue
		}
		fmt.Printf("| %s | %.1f | %.3f | %.1f | %.1f | %.1f |\n",
			cfg.name, rate(best), best.elapsed.Seconds(), mib(best.bytes),
			float64(best.rssKiB)/1024, float64(best.ttfb.Microseconds())/1000)
	}

	fmt.Println()
	var lv []int
	for _, s := range strings.Split(*levels, ",") {
		var n int
		if _, err := fmt.Sscan(s, &n); err == nil && n > 0 {
			lv = append(lv, n)
		}
	}
	sort.Ints(lv)
	plain := config{name: "tar", format: "tar"}
	gz := config{name: "tar.gz", format: "tar.gz"}
	fmt.Println("| Format | conc 1 | conc 4 | conc 8 | (aggregate MiB/s) |")
	fmt.Println("|---|---|---|---|---|")
	for _, cfg := range []config{plain, gz} {
		res := concurrency(*repo, *rev, cfg, lv, 2)
		fmt.Printf("| %s |", cfg.name)
		for _, l := range lv {
			fmt.Printf(" %.1f |", res[l])
		}
		fmt.Println()
	}

	fmt.Println()
	for _, cfg := range []config{{name: "tar", format: "tar"}, {name: "tar.gz", format: "tar.gz"}} {
		sha, same, err := determinism(*repo, *rev, cfg, 3)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		fmt.Printf("determinism %-7s same_across_3_runs=%v sha256=%s\n", cfg.name, same, sha[:16])
		if *cloneDir != "" {
			if err := cloneTo(*repo, *cloneDir); err != nil {
				fmt.Fprintln(os.Stderr, "clone:", err)
				continue
			}
			r, err := runArchive(*cloneDir, *rev, cfg)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				continue
			}
			fmt.Printf("determinism %-7s same_in_fresh_clone=%v\n", cfg.name, r.sha == sha)
		}
	}
}
