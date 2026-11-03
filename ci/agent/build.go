package agent

// Building a custom image from a .vole/images definition.
//
// The job carries the pinned definition text and its digest, so the runner does
// not need to read the repository again and cannot build a definition that changed
// after the job was queued. The image is tagged by that digest, which makes a
// second job with the same definition reuse the first build.

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/ci/container"
)

const imageBuildTimeout = 30 * time.Minute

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

	dockerfile, err := ci.RenderImage(job.ImageDefinition)
	if err != nil {
		return "", fmt.Errorf("image-file %q: %w", job.ImageFile, err)
	}
	dir, err := os.MkdirTemp("", "vole-image-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		return "", err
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
		return "", errLeaseLost
	}
	if canceled {
		return "", errCanceled
	}
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("building image-file %q timed out after %s", job.ImageFile, imageBuildTimeout)
	}
	if code != 0 {
		return "", fmt.Errorf("building image-file %q exited %d", job.ImageFile, code)
	}
	if !container.Exists(box.Runtime, tag) {
		return "", fmt.Errorf("building image-file %q produced no image tagged %s", job.ImageFile, tag)
	}
	fmt.Fprintf(log, "\nimage-file %s: built %s\n", job.ImageFile, tag)
	return tag, nil
}
