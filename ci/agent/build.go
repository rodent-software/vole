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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci"
)

const imageBuildTimeout = 30 * time.Minute

// resolveImage returns the reference to run. A registry image is used as written;
// an image-file definition is built locally and cached under a digest tag.
func (s *runnerSession) resolveImage(job *runnerJob, cfg containerConfig, log *strings.Builder, lease time.Duration) (string, error) {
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
	tag := imageTag(job)
	if cfg.pull != "always" && imageExists(cfg.runtime, tag) {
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
	case cfg.pull == "always" && cfg.runtime == "podman":
		args = append(args, "--pull=always")
	case cfg.pull == "always":
		args = append(args, "--pull")
	}
	ctx, cancel := context.WithTimeout(context.Background(), imageBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cfg.runtime, args...)
	code, out, lost := s.runCommand(ctx, cmd, job.ID, lease, nil)
	log.WriteString(out)
	if lost {
		return "", errLeaseLost
	}
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("building image-file %q timed out after %s", job.ImageFile, imageBuildTimeout)
	}
	if code != 0 {
		return "", fmt.Errorf("building image-file %q exited %d", job.ImageFile, code)
	}
	if !imageExists(cfg.runtime, tag) {
		return "", fmt.Errorf("building image-file %q produced no image tagged %s", job.ImageFile, tag)
	}
	fmt.Fprintf(log, "\nimage-file %s: built %s\n", job.ImageFile, tag)
	return tag, nil
}

func imageTag(job *runnerJob) string {
	sha := job.ImageSHA
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return "vole/image-file:" + job.ImageFile + "-" + sha
}

func imageExists(runtime, ref string) bool {
	return exec.Command(runtime, "image", "inspect", ref).Run() == nil
}
