package paca

// Windows has no executable bit on disk, so Paca's tar of a Windows host
// checkout carries every file as non-executable. A Linux guest still needs to
// run the scripts Git marks executable. Git's index keeps the mode even when
// the host filesystem cannot, so after copy-in Vole reads the executable paths
// from the checkout and restores their mode inside the guest.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"rodent.software/vole/ci/execute"
)

// shouldRestoreExecutableBits reports whether a job needs the git-index mode
// restore. A Windows guest has no POSIX mode, and Unix hosts keep the checkout
// modes in their own filesystem.
func shouldRestoreExecutableBits(hostOS, guestOS string) bool {
	return hostOS == "windows" && guestOS != "windows"
}

// gitExecutableFiles returns the checkout-relative paths whose Git index mode
// is 100755. A directory without .git is not a checkout Vole prepared, so it
// has no index to consult.
func gitExecutableFiles(ctx context.Context, workHost string) ([]string, error) {
	if workHost == "" {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(workHost, ".git")); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", workHost, "ls-files", "--stage", "-z")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files --stage: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return parseExecutableFiles(out), nil
}

// parseExecutableFiles reads `git ls-files --stage -z`: NUL-terminated entries
// of "<mode> <object> <stage>\t<path>". Only stage-0 regular files with the
// executable mode matter; symlinks and unmerged entries do not.
func parseExecutableFiles(out []byte) []string {
	var files []string
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		tab := bytes.IndexByte(entry, '\t')
		if tab < 0 {
			continue
		}
		fields := bytes.Fields(entry[:tab])
		if len(fields) < 3 || string(fields[0]) != "100755" || string(fields[2]) != "0" {
			continue
		}
		files = append(files, string(entry[tab+1:]))
	}
	return files
}

// shellQuote single-quotes one path for a POSIX shell, so names with spaces,
// quotes, glob characters, or leading dashes reach chmod unchanged.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// chmodScripts builds shell commands that restore executable modes in the job
// checkout. The commands run with the checkout as their working directory, so
// each path is prefixed "./" to keep a leading dash from looking like an
// option. Batching stays below the Windows command-line limit.
func chmodScripts(paths []string) []string {
	const maxScript = 6000
	const prefix = "chmod 0755 "
	var scripts []string
	var args []string
	size := len(prefix)
	flush := func() {
		if len(args) == 0 {
			return
		}
		scripts = append(scripts, prefix+strings.Join(args, " "))
		args = nil
		size = len(prefix)
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		arg := shellQuote("./" + path)
		if len(args) > 0 && size+1+len(arg) > maxScript {
			flush()
		}
		args = append(args, arg)
		size += 1 + len(arg)
	}
	flush()
	return scripts
}

// restoreExecutableBits reads the executable paths from the host checkout's
// Git index and chmods them in the guest after copy-in.
func (e *Executor) restoreExecutableBits(ctx context.Context, sb *sandbox, workHost string) error {
	paths, err := gitExecutableFiles(ctx, workHost)
	if err != nil {
		return err
	}
	run := sb.runner
	if run == nil {
		run = execute.Direct{}
	}
	for _, script := range chmodScripts(paths) {
		timeoutCtx, cancel := context.WithTimeout(ctx, copyTimeout)
		cmd := sb.Exec(timeoutCtx, script)
		var output bytes.Buffer
		code, lost, canceled := run.Run(timeoutCtx, cmd, &output)
		cancel()
		if lost {
			return fmt.Errorf("restore executable bits: %w", execute.ErrLeaseLost)
		}
		if canceled {
			return fmt.Errorf("restore executable bits: %w", execute.ErrCanceled)
		}
		if code != 0 {
			return fmt.Errorf("restore executable bits failed with exit status %d: %s", code, strings.TrimSpace(output.String()))
		}
	}
	return nil
}
