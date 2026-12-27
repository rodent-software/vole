package agent

// Pinned artifact inputs: download the exact OIDs the server resolved, verify their
// content and manifest, and materialize them into the checkout before the first
// workflow step. Nothing is written into the checkout until every file has been
// downloaded and verified.

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/client"
)

type plannedInput struct {
	dest string
	file runnerInputFile
}

// materializeInputs fetches each pinned input through the same git-lfs SSH
// transfer session uploads use, verifies object ids/sizes, and moves the files
// into place. A destination that collides with the checkout or another input is
// refused before any file is written.
func (s *runnerSession) materializeInputs(remote string, job *runnerJob, work string, inputs []runnerInput, lease time.Duration, log io.Writer) error {
	if len(inputs) == 0 {
		return nil
	}
	var plan []plannedInput
	var targets []string
	for _, input := range inputs {
		if err := ci.ValidateInputPath(input.Path); err != nil {
			return fmt.Errorf("input %q path: %w", input.Artifact, err)
		}
		if len(input.Files) == 0 {
			return fmt.Errorf("input %q has no files", input.Artifact)
		}
		for _, f := range input.Files {
			if err := runs.ValidArtifactPath(f.Name); err != nil {
				return fmt.Errorf("input %q file: %w", input.Artifact, err)
			}
			target := input.Path
			if len(input.Files) > 1 {
				target = input.Path + "/" + f.Name
			}
			if err := runs.ValidArtifactPath(target); err != nil {
				return fmt.Errorf("input %q destination: %w", input.Artifact, err)
			}
			for _, previous := range targets {
				if target == previous || strings.HasPrefix(target, previous+"/") || strings.HasPrefix(previous, target+"/") {
					return fmt.Errorf("input destinations %q and %q overlap", previous, target)
				}
			}
			if err := checkInputDestination(work, target); err != nil {
				return fmt.Errorf("input %q: %w", input.Artifact, err)
			}
			targets = append(targets, target)
			plan = append(plan, plannedInput{dest: target, file: f})
		}
	}
	url, err := client.RepoURL(remote, job.Repo)
	if err != nil {
		return err
	}
	tx, err := client.DialTransfer(url, "download")
	if err != nil {
		return fmt.Errorf("connect to fetch %d input file(s): %w", len(plan), err)
	}
	defer tx.Close()

	// Move to a temporary directory beside the job tree, then rename into the
	// checkout only after every object passes its digest check. The job tree and
	// the temporary directory are on the same filesystem, so rename is atomic.
	tmpDir, err := os.MkdirTemp(filepath.Dir(work), "inputs-"+job.ID+"-")
	if err != nil {
		return fmt.Errorf("prepare input staging directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	stop := make(chan struct{})
	var beat sync.WaitGroup
	if lease > 0 {
		beat.Add(1)
		go func() {
			defer beat.Done()
			interval := lease / 3
			if interval < time.Second {
				interval = time.Second
			}
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					if !s.heartbeat(job.ID) {
						return
					}
				}
			}
		}()
	}
	stopBeat := func() {
		select {
		case <-stop:
		default:
			close(stop)
		}
		beat.Wait()
	}
	defer stopBeat()

	staged := make([]string, len(plan))
	for i, p := range plan {
		tmp := filepath.Join(tmpDir, fmt.Sprintf("%d.part", i))
		if err := tx.DownloadTo(p.file.OID, p.file.Size, tmp); err != nil {
			return fmt.Errorf("fetch input file %s: %w", p.file.Name, err)
		}
		mode := os.FileMode(0o644)
		if p.file.Mode&0o111 != 0 {
			mode = 0o755
		}
		if err := os.Chmod(tmp, mode); err != nil {
			return fmt.Errorf("set mode on input file %s: %w", p.file.Name, err)
		}
		staged[i] = tmp
	}
	// Everything is downloaded and verified. Re-check destinations immediately
	// before writing, then move the files into the clean checkout.
	for i, p := range plan {
		if err := checkInputDestination(work, p.dest); err != nil {
			return fmt.Errorf("input destination %q: %w", p.dest, err)
		}
		full := filepath.Join(work, filepath.FromSlash(p.dest))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return fmt.Errorf("create input directory for %q: %w", p.dest, err)
		}
		if err := os.Rename(staged[i], full); err != nil {
			return fmt.Errorf("place input at %q: %w", p.dest, err)
		}
	}
	for _, input := range inputs {
		fmt.Fprintf(log, "input %s <- run %s/%s attempt %d (%d file(s), sha256:%s)\n",
			input.Artifact, input.ProducerRun, input.ProducerJob, input.ProducerAttempt,
			len(input.Files), input.Digest)
	}
	return nil
}

func checkInputDestination(work, rel string) error {
	if err := ci.ValidateInputPath(rel); err != nil {
		return err
	}
	dir := path.Dir(rel)
	if dir != "." && dir != "/" {
		current := ""
		for _, segment := range strings.Split(dir, "/") {
			if current == "" {
				current = segment
			} else {
				current += "/" + segment
			}
			full := filepath.Join(work, filepath.FromSlash(current))
			info, err := os.Lstat(full)
			if os.IsNotExist(err) {
				break
			}
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("parent %q is a symbolic link", current)
			}
			if !info.IsDir() {
				return fmt.Errorf("parent %q is not a directory", current)
			}
		}
	}
	full := filepath.Join(work, filepath.FromSlash(rel))
	if _, err := os.Lstat(full); err == nil {
		return fmt.Errorf("destination %q already exists in the checkout", rel)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}
