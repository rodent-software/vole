package agent

// Building a custom image from a .vole/images definition.
//
// The job carries the pinned definition text and its digest, so the runner does
// not need to read the repository again and cannot build a definition that changed
// after the job was queued. The image is tagged by that digest, which makes a
// second job with the same definition reuse the first build.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/ci/container"
)

const imageBuildTimeout = 30 * time.Minute

// One build per digest, per process.
//
// With --jobs, two slots can lease jobs that name the same image-file: same bytes,
// same tag, twice the CPU and twice the disk, and two processes racing to tag the
// result. The first slot builds; the others wait on the same answer.
//
// Waiting is not free. A build can run for half an hour, and a runner that stops
// hearing from the queue loses the run it is holding, so a waiter keeps its lease
// alive exactly as a build of its own would have, and stops when the lease or the
// run goes away.
//
// Two runners sharing a --dir can still both build the digest. That is waste, not
// damage: the definition is pinned by digest, so both builds produce the same image
// under the same tag. Serialising that too would need a lock file per digest beside
// the caches, which is more machinery than the case is worth.

// imageBuild is one in-flight build of a digest. done closes when the attempt has an
// answer, success or failure; err is that answer.
type imageBuild struct {
	done chan struct{}
	err  error
}

// imageBuilds is the set of builds this process has in flight, shared by its slots.
type imageBuilds struct {
	mu      sync.Mutex
	running map[string]*imageBuild
}

// join makes this caller the builder of tag, or hands it the build already running.
func (b *imageBuilds) join(tag string) (build *imageBuild, mine bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cur, ok := b.running[tag]; ok {
		return cur, false
	}
	if b.running == nil {
		b.running = make(map[string]*imageBuild)
	}
	build = &imageBuild{done: make(chan struct{})}
	b.running[tag] = build
	return build, true
}

// leave forgets a finished build, so the next job that wants the digest asks the
// runtime again — which is also how an image somebody deleted gets rebuilt.
func (b *imageBuilds) leave(tag string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.running, tag)
}

// resolveImage returns the reference to run. A registry image is used as written;
// an image-file definition is built locally and cached under a digest tag.
func (s *runnerSession) resolveImage(job *runnerJob, box runnerBox, log io.Writer, lease time.Duration) (string, error) {
	if job.ImageFile == "" {
		if err := ci.ValidImageRef(job.Image); err != nil {
			return "", fmt.Errorf("the job image: %w", err)
		}
		return job.Image, nil
	}
	if job.ImageDefinition == "" {
		return "", fmt.Errorf("image-file %q has no pinned definition", job.ImageFile)
	}
	if job.ImageSHA == "" {
		return "", fmt.Errorf("image-file %q has no definition digest", job.ImageFile)
	}
	tag := container.ImageTag(job.ImageFile, job.ImageSHA)
	if box.Pull != "always" && container.Exists(box.Runtime, tag) {
		fmt.Fprintf(log, "image-file %s: using cached %s\n", job.ImageFile, tag)
		return tag, nil
	}
	if box.builds == nil {
		// A runnerBox built by hand (a test, or a caller that never validated) has no
		// shared state to join; building alone is what it did before --jobs.
		if err := s.buildImageFile(job, tag, box, log, lease); err != nil {
			return "", err
		}
		return tag, nil
	}

	build, mine := box.builds.join(tag)
	if mine {
		err := s.buildImageFile(job, tag, box, log, lease)
		build.err = err
		// Leave before closing, so a job that arrives after this one takes the
		// finished entry starts a fresh build instead of reading an answer about a
		// digest it did not ask for. Waiters already on done are unaffected.
		box.builds.leave(tag)
		close(build.done)
		if err != nil {
			return "", err
		}
		return tag, nil
	}

	// Another slot is building it. The line goes in this job's log so a reader knows
	// why the steps have not started.
	fmt.Fprintf(log, "image-file %s: %s is being built by another job; waiting\n", job.ImageFile, tag)
	if err := s.waitForBuild(build, lease, job.ID, log); err != nil {
		return "", err
	}
	if build.err != nil {
		// A failed build is this job's failure too: the same definition would fail
		// the same way, and a second attempt would only spend the time again. A lease
		// that went away belongs to the builder, though, and means only that nobody
		// may run this image on this runner's word.
		if errors.Is(build.err, errLeaseLost) || errors.Is(build.err, errCanceled) {
			return "", build.err
		}
		return "", fmt.Errorf("image-file %q: %w", job.ImageFile, build.err)
	}
	return tag, nil
}

// buildImageFile renders the pinned definition, builds it, and tags the result by
// its digest.
func (s *runnerSession) buildImageFile(job *runnerJob, tag string, box runnerBox, log io.Writer, lease time.Duration) error {
	dockerfile, err := ci.RenderImage(job.ImageDefinition)
	if err != nil {
		return fmt.Errorf("image-file %q: %w", job.ImageFile, err)
	}
	dir, err := os.MkdirTemp("", "vole-image-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		return err
	}

	args := []string{"build", "-t", tag, "-f", filepath.Join(dir, "Dockerfile"), dir}
	switch {
	case box.Pull == "always" && box.Runtime == "podman":
		args = append(args, "--pull=always")
	case box.Pull == "always":
		args = append(args, "--pull")
	}
	ctx, cancel := context.WithTimeout(context.Background(), imageBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, box.Runtime, args...)
	code, lost, canceled := s.runCommand(ctx, cmd, job.ID, lease, nil, log)
	if lost {
		return errLeaseLost
	}
	if canceled {
		return errCanceled
	}
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("building image-file %q timed out after %s", job.ImageFile, imageBuildTimeout)
	}
	if code != 0 {
		return fmt.Errorf("building image-file %q exited %d", job.ImageFile, code)
	}
	if !container.Exists(box.Runtime, tag) {
		return fmt.Errorf("building image-file %q produced no image tagged %s", job.ImageFile, tag)
	}
	fmt.Fprintf(log, "\nimage-file %s: built %s\n", job.ImageFile, tag)
	return nil
}

// waitForBuild waits for another slot's build, keeping this job's lease alive for
// as long as a build of its own would have. A waiter that went quiet would be
// requeued to somebody else mid-wait, and would then go on to run a job the queue
// no longer considers its own.
func (s *runnerSession) waitForBuild(build *imageBuild, lease time.Duration, runID string, log io.Writer) error {
	interval := lease / 3
	if interval < time.Second {
		interval = time.Second
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-build.done:
			return nil
		case <-tick.C:
			rep, err := s.call(runnerRequest{Op: "heartbeat", Run: runID})
			if err != nil || !rep.OK {
				return errLeaseLost
			}
			if rep.Cancel != "" {
				fmt.Fprintf(log, "\nthe run was canceled by %s; stopping\n", rep.Cancel)
				return errCanceled
			}
		}
	}
}
