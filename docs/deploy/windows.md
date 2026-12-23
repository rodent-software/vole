# Deploy on Windows

!!! warning "The MSI is not Authenticode-signed"
    Windows shows an unknown-publisher prompt. Check the download against the
    release's GPG-signed `SHA256SUMS` instead of trusting the prompt.
    Authenticode and winget are tracked in
    [#408](https://rodent.software/vole/n/408).

## Requirements

- Windows Server 2019 or later, or Windows 10/11, `amd64`.
- **Git for Windows** with `git.exe` on the machine `PATH`. The server shells out
  to git for every push, clone, and metadata write, and the install initializes
  the instance, so nothing works without it.
- A DNS name such as `forge.example.com` if you want HTTPS.
- An elevated PowerShell.

## 1. Install the package

Run the install script from an elevated PowerShell:

```powershell
Invoke-WebRequest https://rodent.software/vole/channels/stable/install.ps1 -OutFile install.ps1
.\install.ps1
```

`-Version v0.2.0` installs a pinned release, `-Channel` follows another channel,
and `-DryRun` prints the plan without changing anything. To install the MSI
directly, download `vole-windows-amd64.msi` from the
[stable channel](https://rodent.software/vole/channels/stable) and run it with
`msiexec /i`.

The installer does the part a service needs:

| What | Where |
|---|---|
| Binary | `C:\Program Files\Vole\vole.exe`, with `LICENSE` and `NOTICE` beside it |
| Service | `Vole`, running as the virtual account `NT SERVICE\Vole` |
| Configuration | `%ProgramData%\Vole\vole.toml`, written with a documented default when absent |
| Data | the `data_dir` that configuration names, `%ProgramData%\Vole\data` by default |
| Log | `<data_dir>\logs\serve.log` |
| Event Log | source `Vole` in the Application log, for start and stop failures |

It registers the service to start automatically after a short delay, creates the
instance database if it is not there, gives the
service account access to the data, log, and configuration, and starts the
service. It does not create an administrator: who administers the instance is
your decision, not the package's.

The configuration and the data are not package files. Uninstalling removes the
service and the binary and leaves both in place.

## 2. Configure

Edit `%ProgramData%\Vole\vole.toml` and restart the service:

```powershell
& "C:\Program Files\Vole\vole.exe" service stop
notepad "$env:ProgramData\Vole\vole.toml"
& "C:\Program Files\Vole\vole.exe" service start
```

The default serves `http://127.0.0.1:8080` and chooses SSH automatically on each
start: if port 22 is free, Vole binds `0.0.0.0:22` itself and clone URLs carry
no port; if another service such as Windows OpenSSH already uses 22, Vole falls
back to `0.0.0.0:2222` and clone URLs carry `:2222`. To serve the forge itself,
set `public_url` and `https_addr`:

```toml
data_dir = 'C:\ProgramData\Vole\data'
http_addr  = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "you@example.com"
ssh_listen = "auto"
```

Windows has no privileged ports, so binding 80, 443, and 22 needs no capability
change. ACME needs the DNS name to resolve to this machine and port 80 reachable
from the internet. `ssh_listen = "auto"` resolves at `vole serve` startup without
editing OpenSSH; set `ssh_listen = "tcp"` with an explicit `ssh_addr` to pin a
port, or `"none"` to disable SSH. Windows OpenSSH cannot front Vole, so if it
owns port 22 the automatic choice is 2222.

## 3. Create the first administrator

Run this in the elevated session. The data files name only the service account,
`SYSTEM`, and `Administrators`, so an unelevated prompt cannot read them even if
you are an administrator.

```powershell
$cfg = "$env:ProgramData\Vole\vole.toml"
& "C:\Program Files\Vole\vole.exe" admin --config $cfg account create admin `
    --key "$env:USERPROFILE\.ssh\id_ed25519.pub" --role admin
```

Further administration can run from your own machine over the instance's SSH
listener:

```sh
vole admin --remote ssh://git@forge.example.com account invite admin
vole admin --remote ssh://git@forge.example.com repo create demo
```

When Vole owns port 22 the remote has no port; if it fell back to 2222, add
`:2222` to each remote (`ssh://git@forge.example.com:2222`).

## 4. Open the firewall

The installer does not change firewall rules, the same way the Linux package
leaves your sshd alone.

```powershell
foreach ($p in 22, 80, 443) {
    New-NetFirewallRule -Name "vole-$p" -DisplayName "Vole $p" `
        -Direction Inbound -Protocol TCP -LocalPort $p -Action Allow
}
# only if port 22 is already in use and Vole falls back to 2222:
# New-NetFirewallRule -Name "vole-2222" -DisplayName "Vole 2222" `
#     -Direction Inbound -Protocol TCP -LocalPort 2222 -Action Allow
```

Keep port 80 open for HTTP-01 certificate renewal. Open 22 for Vole's direct SSH
listener, or 2222 when port 22 is occupied and Vole uses the fallback.

## 5. Verify

```powershell
& "C:\Program Files\Vole\vole.exe" version
curl.exe -sS -o NUL -w "%{http_code}`n" https://forge.example.com/
& "C:\Program Files\Vole\vole.exe" service status
Get-Content "$env:ProgramData\Vole\data\logs\serve.log" -Tail 20
```

The HTTP check should print `200`, and the service should report `Running`.

Then clone something from your own machine:

```sh
git clone ssh://git@forge.example.com/demo.git
```

Use `:2222` in the URL when the startup log shows the fallback listener:
`Get-Content "$env:ProgramData\Vole\data\logs\serve.log" | Select-String listening`.

## MSI behavior

The MSI is built with wixl because WiX refuses to build anywhere but Windows and
the release runs on Linux. Its limits shape the package: it cannot preserve files
across an uninstall, edit `PATH`, or schedule rollback actions, so the
configuration and data directory belong to `vole service install` instead of the
package.

The MSI registers the `Vole` service by running `vole service install`, so the
account, recovery actions, and command line are the same for an MSI,
`install.ps1`, and a hand-run install. Uninstall stops and deletes the service
before the files go, and leaves the configuration and instance data in place.

Upgrading is installing a newer MSI. Pre-release tags have no MSI, because an MSI
version cannot carry a pre-release suffix; those releases publish the Windows
binary only.

## Upgrading

Install the newer MSI, or run `install.ps1` again; there is no separate upgrade
command.

```powershell
.\install.ps1 -Version v0.2.1
```

The old product is removed before the new files are copied, so the running
service is stopped before its executable would be locked, and then the new
version is installed, initialized, and started. The configuration and the data
are untouched, and database migrations run on start. Back up before upgrading:
[back up an instance](../backup-and-restore.md#back-up-an-instance).

A pre-release tag has no MSI — an MSI version cannot carry a pre-release suffix
here — so those releases publish the Windows binary only. Install one as
described below.

## From a binary

For a pre-release, a build from a checkout, or a machine without the package:

```powershell
New-Item -ItemType Directory -Force 'C:\Program Files\Vole' | Out-Null
Copy-Item .\vole.exe 'C:\Program Files\Vole\vole.exe'
& "C:\Program Files\Vole\vole.exe" service install
& "C:\Program Files\Vole\vole.exe" service start
```

`service install` with no `--config` writes the documented default to
`%ProgramData%\Vole\vole.toml`, initializes the instance, registers the service,
and gives the service account access to the files. `service uninstall` stops and
removes it and leaves the configuration and data alone. The same commands are
what the MSI runs.

## What is not supported yet

- **Authenticode signing and winget.** The MSI is unsigned, and there is no
  package-manager entry yet; see
  [#408](https://rodent.software/vole/n/408). arm64 is not built.

## Put sshd in front of Vole

The automatic sshd front door is not supported on Windows: Microsoft's OpenSSH
does not implement `AuthorizedKeysCommand`/`AuthorizedKeysCommandUser`, which
Vole uses to map keys to accounts and mint per-session tokens, and it has no
per-account login shell or POSIX `exec` handoff. Use the default
`ssh_listen = "auto"`: Vole binds port 22 itself when it is free, and otherwise
falls back to 2222. If Windows OpenSSH already listens on 22, Vole cannot share
that port and uses 2222.

## CI runners on Windows

The package installs the forge server and CLI, and its `vole.exe` includes
`vole runner`; it does not install Paca or configure a runner. A Windows amd64
host with Hyper-V can run `windows/amd64` jobs in prepared Windows VHDX images,
and `linux/amd64` jobs through HCS direct kernel boot when Paca's Linux guest
assets are installed.

You need a Windows host with Hyper-V and membership in Hyper-V Administrators,
Paca installed with `paca.exe` on the runner account's `PATH` (or `PACA_BIN`
set), a prepared Windows base image with `paca-agent.exe` installed as the
`paca-agent` service for Windows jobs, and Paca's Linux guest assets installed as
that account for Linux jobs (`paca assets install-linux`, which writes `vmlinuz`
and `paca-initramfs.cpio.gz` under `%ProgramData%\Paca\assets\linux`). The
runner also needs `git.exe` and `ssh.exe` on `PATH`, an SSH key for an account
with the `runner` role on each repository, and a `known_hosts` file for the
instance. Images in the instance's `paca` repository are pulled from the
`--remote` instance automatically; set `PACA_REMOTE` for the account or list
other stores in `<PACA_HOME>/remotes.json` when a workflow pulls from another
repository. See
[Set up a runner](../runner.md#start-a-runner) and
[Register and authorize the runner](../runner.md#register-and-authorize-the-runner).

Use `ssh://git@forge.example.com` when the forge owns port 22, or
`ssh://git@forge.example.com:2222` when it fell back. Start it inline to verify
the connection:

```powershell
& "C:\Program Files\Vole\vole.exe" runner `
  --remote ssh://git@forge.example.com `
  --dir C:\ProgramData\Vole\runner `
  --repos demo `
  --network bridge `
  --memory 4G --cpus 2 `
  --known-hosts C:\ProgramData\Vole\runner_known_hosts `
  --guest windows/amd64 --guest linux/amd64
```

Without `--guest`, a Windows amd64 runner advertises `windows/amd64` and, when
Paca's Linux assets are installed, `linux/amd64`. Pass `--guest windows/amd64`
to restrict it to Windows jobs, or repeat `--guest` to list both.

### Install the runner as a service

`vole service install --role runner` registers a separate `VoleRunner` service
with the Windows service manager. It starts at boot after a short delay, restarts
after a failure, and drains in-flight jobs on stop. Run it from an elevated
PowerShell. The runner account must be able to manage Hyper-V VMs, read and
write Paca's home directory, and read the runner's SSH key. A dedicated user
account needs `--password-stdin`; `NT AUTHORITY\SYSTEM` needs no password:

```powershell
$cred = Get-Credential -UserName 'FORGE\ci-runner' -Message 'Vole runner account'
$cred.GetNetworkCredential().Password | & "C:\Program Files\Vole\vole.exe" `
  service install --role runner `
  --account $cred.UserName --password-stdin `
  --remote ssh://git@forge.example.com `
  --repos demo `
  --network bridge `
  --memory 4G --cpus 2 `
  --known-hosts C:\ProgramData\Vole\runner_known_hosts `
  --guest windows/amd64 --guest linux/amd64
```

`--dir` defaults to `C:\ProgramData\Vole\runner` and `--log-file` to
`runner.log` there; pass absolute paths for both when you want another place.
The runner takes the same options as `vole runner`; `--remote`, `--account`, and
either `--known-hosts` or `--insecure-host-key` are required, and `--once` is
refused because a service that exits after one job would restart in a loop. The
installer grants the service account access to the runner directory and log;
grant it access to Paca's home and membership in `Hyper-V Administrators` before
starting the service when you use a dedicated account.

Control it with the role flag:

```powershell
& "C:\Program Files\Vole\vole.exe" service start  --role runner
& "C:\Program Files\Vole\vole.exe" service status --role runner
& "C:\Program Files\Vole\vole.exe" service stop   --role runner
```

`--role serve` (the default) continues to manage the forge server service.

### Run the runner from a Scheduled Task

If a service is not suitable, register a Scheduled Task that starts the runner
at boot under an account that can manage Hyper-V VMs and read the runner's SSH
key, for example in an elevated PowerShell:

```powershell
$cred = Get-Credential -UserName 'FORGE\ci-runner' -Message 'Vole runner account'
$args = 'runner --remote ssh://git@forge.example.com --dir C:\ProgramData\Vole\runner --repos demo --network bridge --memory 4G --cpus 2 --known-hosts C:\ProgramData\Vole\runner_known_hosts --guest windows/amd64 --guest linux/amd64'
$action = New-ScheduledTaskAction -Execute 'C:\Program Files\Vole\vole.exe' -Argument $args
$trigger = New-ScheduledTaskTrigger -AtStartup
$settings = New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName 'Vole Runner' -Action $action -Trigger $trigger -Settings $settings -User $cred.UserName -Password $cred.GetNetworkCredential().Password
```

Paths in the task must be absolute because the service account does not start in
your checkout. Make sure `paca.exe`, `git.exe`, and `ssh.exe` are on the machine
`PATH` or set `PACA_BIN` and `PACA_HOME` for the account. The task restarts the
runner after a failure; `vole runner --once` is also available when an external
scheduler should own the retry loop.

## Windows troubleshooting

- **The service did not start.** `vole service status` (or
  `vole service status --role runner`) prints its state and command line, and
  the Application event log has the error under source `Vole` or `VoleRunner`. Running the printed command in an elevated console shows the same
  failure on stderr.
- **The install failed.** `install.ps1` prints the Windows Installer log's path.
  For a direct MSI install, add `/l*v install.log` and read that file; the
  failing custom action is the one named `ServiceInstall`. If the service was
  registered by hand before, remove it first with `vole service uninstall`: the
  package installs the service with the same command, which refuses to replace
  an existing registration.
- **`access is denied` on the data directory.** Something changed the files'
  access lists after the install. Re-run `service install` to rewrite them, or
  compare with `Get-Acl`.
- **Git operations fail.** `git.exe` is not on the machine `PATH`. Services read
  the machine environment, not a user's.
- **SSH clones use the wrong port.** The startup log's `listening` line reports
  the chosen `ssh` address (`0.0.0.0:22` or `0.0.0.0:2222`); use that port in
  remotes. When Windows OpenSSH already listens on 22, Vole falls back to 2222.

## Next

- [Deploy on macOS](macos.md) — Homebrew and launchd.
- [Runners](../runner.md) — install a runner on Linux, macOS, or Windows.
- [MSI behavior](#msi-behavior) — the package layout and upgrade path.
