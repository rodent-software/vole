package paca

// Linux guest credential and secret handling.
//
// Paca exposes the job's extra directories as host-backed 9p or virtio-fs
// shares. Those transports report the host file's uid, gid, and mode inside
// the guest rather than mapping it to guest root, so a host file written by
// the unprivileged runner account (for example uid 1000) is owned by that same
// uid in the guest. A guest account that happens to share that uid could read
// the 0600 run credential, and Paca's read-only secret staging has the same
// ownership. The guest root account cannot chown a host-backed file to root.
//
// Vole therefore moves the run directory and the secrets file out of their
// host-backed shares into guest-local storage, detaches the shares, and sets
// root ownership and the modes the Linux guest contract requires:
//
//   - /run/vole             root:root 0700
//   - /run/vole/id_bot      root:root 0600
//   - /run/vole/event.json  root:root 0600
//   - /run/vole/known_hosts root:root 0644
//   - /tmp/vole-secrets.env root:root 0600
//
// It runs once, as root, before any workflow step starts. macOS guests copy
// shares into the guest and Windows guests use a different path layout, so
// neither uses this Linux contract.

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"rodent.software/vole/ci/execute"
)

// hardeningMarker identifies the setup script in fake Paca test runtimes. Real
// guests execute the whole script; test runtimes can skip the path rewriting
// that would otherwise act on ordinary host files.
const hardeningMarker = "# vole-linux-guest-hardening"

// linuxGuestHardeningScript builds the root setup script. secretsFile is the
// absolute in-guest path every step sources, or empty when the job has no
// delivered secrets. Paths are quoted with the same helper as execbits so a
// test root with unusual characters works without changing production paths.
func linuxGuestHardeningScript(root, secretsFile string) string {
	quote := shellQuote
	runDir := root + "/run/vole"
	runNewPrefix := root + "/run/.vole-run."
	mounts := root + "/proc/mounts"
	pacaSecrets := root + "/paca/secrets"

	var b strings.Builder
	b.WriteString(hardeningMarker + "\n")
	b.WriteString(`set -eu
umask 077
mounted() {
  [ -r ` + quote(mounts) + ` ] || return 1
  while read -r _dev mount _rest; do
    [ "$mount" = "$1" ] && return 0
  done < ` + quote(mounts) + `
  return 1
}
unmount() {
  if /bin/umount "$1" 2>/dev/null; then return 0; fi
  /bin/umount -l "$1"
}
`)
	fmt.Fprintf(&b, `run_dir=%s
run_tmp=%s$$
/bin/rm -rf "$run_tmp"
/bin/mkdir -p "$run_tmp"
if [ -d "$run_dir" ]; then
  /bin/cp -R "$run_dir"/. "$run_tmp"/
  if mounted "$run_dir"; then unmount "$run_dir"; fi
  /bin/rm -rf "$run_dir"
fi
/bin/mv "$run_tmp" "$run_dir"
/bin/chown 0:0 "$run_dir"
/bin/chmod 0700 "$run_dir"
if [ -f "$run_dir/id_bot" ]; then
  /bin/chown 0:0 "$run_dir/id_bot"
  /bin/chmod 0600 "$run_dir/id_bot"
fi
if [ -f "$run_dir/event.json" ]; then
  /bin/chown 0:0 "$run_dir/event.json"
  /bin/chmod 0600 "$run_dir/event.json"
fi
if [ -f "$run_dir/known_hosts" ]; then
  /bin/chown 0:0 "$run_dir/known_hosts"
  /bin/chmod 0644 "$run_dir/known_hosts"
fi
`, quote(runDir), quote(runNewPrefix))
	if secretsFile != "" {
		secretsTarget := root + secretsFile
		fmt.Fprintf(&b, `secrets_file=%s
secrets_tmp="$run_dir/.vole-secrets.tmp"
if [ -e "$secrets_file" ] || [ -L "$secrets_file" ]; then
  /bin/rm -f "$secrets_tmp"
  /bin/cat "$secrets_file" > "$secrets_tmp"
  if mounted "$secrets_file"; then unmount "$secrets_file"; fi
  /bin/rm -f "$secrets_file"
  /bin/chown 0:0 "$secrets_tmp"
  /bin/chmod 0600 "$secrets_tmp"
  /bin/mv -f "$secrets_tmp" "$secrets_file"
fi
paca_secrets=%s
if [ -d "$paca_secrets" ]; then
  for m in `+quote(pacaSecrets)+`/*; do
    if [ -e "$m" ] && mounted "$m"; then unmount "$m"; fi
  done
  /bin/rm -rf "$paca_secrets"
fi
`, quote(secretsTarget), quote(pacaSecrets))
	}
	return b.String()
}

// hardenLinuxGuest executes the Linux guest contract setup as root before any
// workflow step runs. If it fails, the caller removes the guest and the job
// fails rather than starting steps without the contract in place.
func (e *Executor) hardenLinuxGuest(ctx context.Context, run execute.Runner, name, secretsFile string) error {
	script := linuxGuestHardeningScript("", secretsFile)
	if run == nil {
		run = execute.Direct{}
	}
	timeoutCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(timeoutCtx, e.binary,
		"exec", name, "--cwd", "/", "--timeout", "0", "--user", "root", "--",
		"/bin/sh", "-c", script)
	var output bytes.Buffer
	code, lost, canceled := run.Run(timeoutCtx, cmd, &output)
	if lost {
		return fmt.Errorf("paca executor: harden Linux guest %s: %w", name, execute.ErrLeaseLost)
	}
	if canceled {
		return fmt.Errorf("paca executor: harden Linux guest %s: %w", name, execute.ErrCanceled)
	}
	if code != 0 {
		if timeoutCtx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("paca executor: harden Linux guest %s timed out after 60s: %s",
				name, strings.TrimSpace(output.String()))
		}
		return fmt.Errorf("paca executor: harden Linux guest %s failed with exit status %d: %s",
			name, code, strings.TrimSpace(output.String()))
	}
	return nil
}
