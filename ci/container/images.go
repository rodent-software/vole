package container

// Image storage is the one part of a runner's disk the runtime owns. Vole cannot
// walk it like a cache and cannot put a quota on it, so the only bound it can
// offer is the runtime's own prune, asked in terms the runtime understands: age.
//
// The policy is deliberately conservative. Pruning is an optimisation, never a
// reason to refuse to serve, so a runtime that will not answer is reported once
// by the caller and then left alone. An image a container is running from is
// never a candidate: every supported runtime refuses to remove one.

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PruneTimeout bounds one prune pass. Removing an old image is local work, but a
// runtime under load can take a while to answer; a runner that gives up says so
// once rather than holding a slot on it.
const PruneTimeout = 10 * time.Minute

// PruneImages reclaims image storage older than age.
//
// all includes tagged images no container references. Without it only dangling
// layers go, which is what a runner that may have to start a job offline can
// afford: a tag may be the only copy of an image it still needs.
//
// The returned count is what the runtime says it reclaimed. It is zero when the
// runtime reports no total, which is a smaller truth than refusing the pass.
func PruneImages(ctx context.Context, cfg Config, age time.Duration, all bool) (int64, error) {
	if age <= 0 {
		return 0, nil
	}
	args := []string{"image", "prune", "--force", "--filter", "until=" + age.String()}
	if all {
		// --all is spelled out rather than -a: docker, podman, and nerdctl all
		// accept it, and a runtime that grew a different short flag should fail
		// loudly on the word rather than on a letter.
		args = append(args, "--all")
	}
	ctx, cancel := context.WithTimeout(ctx, PruneTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cfg.Runtime, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		reason := lastLine(string(out))
		if ctx.Err() == context.DeadlineExceeded {
			reason = fmt.Sprintf("%s image prune did not finish within %s", cfg.Runtime, PruneTimeout)
		}
		if reason == "" {
			reason = err.Error()
		}
		return 0, fmt.Errorf("%s image prune: %s", cfg.Runtime, reason)
	}
	return reclaimedBytes(string(out)), nil
}

// reclaimedBytes reads the total the runtimes print at the end of a prune. The
// number is the runtime's own accounting, not a sum of image sizes: layers are
// shared, so adding sizes per image would claim space that was never freed.
func reclaimedBytes(out string) int64 {
	const marker = "total reclaimed space:"
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if len(line) < len(marker) || !strings.EqualFold(line[:len(marker)], marker) {
			continue
		}
		if n, ok := runtimeBytes(strings.TrimSpace(line[len(marker):])); ok {
			return n
		}
	}
	return 0
}

// runtimeBytes turns the human size a runtime prints ("1.2GB", "512MiB", "0B")
// into bytes. It is deliberately forgiving about the unit: the report is for the
// operator's log line, and getting it slightly wrong is better than a prune that
// did happen being reported as an error.
func runtimeBytes(text string) (int64, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, false
	}
	i := 0
	for i < len(text) && (text[i] >= '0' && text[i] <= '9' || text[i] == '.' || text[i] == ',') {
		i++
	}
	number := strings.ReplaceAll(text[:i], ",", "")
	unit := strings.ToUpper(strings.TrimSpace(text[i:]))
	n, err := strconv.ParseFloat(number, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	mult := float64(1)
	switch unit {
	case "", "B":
	case "K", "KB", "KIB":
		mult = 1 << 10
	case "M", "MB", "MIB":
		mult = 1 << 20
	case "G", "GB", "GIB":
		mult = 1 << 30
	case "T", "TB", "TIB":
		mult = 1 << 40
	case "P", "PB", "PIB":
		mult = 1 << 50
	default:
		return 0, false
	}
	return int64(n * mult), true
}

// imageUse is the boundary between a job acquiring an image and a prune pass.
// A job holds it from before the image is prepared (which may build it) until the
// job's environment is up; a prune takes it exclusively, so an image cannot
// disappear between the prepare and the start.
//
// It lives beside PruneImages rather than in the caller because both sides of the
// boundary are the container backend's: a second backend bounds its own storage its
// own way, and the runner only asks.
type imageUse struct {
	mu sync.RWMutex
}

// hold marks an image as in use and returns the release. A nil guard means the
// caller never asked for one (a Backend built by hand in a test), so holding and
// releasing are no-ops rather than a panic.
func (u *imageUse) hold() func() {
	if u == nil {
		return func() {}
	}
	u.mu.RLock()
	return u.mu.RUnlock
}

// exclusive takes the guard for a prune pass. It does not wait: a job that is
// building or starting an image may hold it for minutes, and a trimmer that
// blocked a pass would be a goroutine waiting on a build rather than a runner
// doing work. A skipped pass costs nothing; the next beat tries again.
func (u *imageUse) exclusive() (func(), bool) {
	if u == nil {
		return func() {}, true
	}
	if !u.mu.TryLock() {
		return nil, false
	}
	return u.mu.Unlock, true
}
