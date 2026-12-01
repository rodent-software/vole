# Deploy Vole on Windows

Windows support covers the forge server and the CLI client, not the CI runner.
There is no installer or package yet
([#408](https://rodent.software/vole/n/408) tracks that), so this page installs
a release binary by hand and registers it as a Windows service. Everything that needs an elevated prompt is
marked; a Server Core machine is enough.

Authenticode signing does not exist yet, so Windows will warn about an unknown
publisher the first time the binary runs. Verify the download against the
release's GPG-signed `SHA256SUMS` instead of trusting the prompt.

## What you need

- Windows Server 2019 or later, or Windows 10/11 for a laptop forge, `amd64`.
- **Git for Windows** with `git.exe` on the machine `PATH`. The server shells out
  to git for every push, clone, and metadata write; nothing works without it.
- The `vole.exe` binary. Until packages exist, build it from the release tag or
  this checkout:

  ```sh
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o vole.exe ./cmd/vole
  ```

- A DNS name such as `forge.example.com` if you want HTTPS.
- An elevated PowerShell for the install and the service commands.

## 1. Put the binary in place

```powershell
New-Item -ItemType Directory -Force 'C:\Program Files\Vole' | Out-Null
Copy-Item .\vole.exe 'C:\Program Files\Vole\vole.exe'
& 'C:\Program Files\Vole\vole.exe' version
```

The service command line uses absolute paths, so nothing has to be added to
`PATH`. Add `C:\Program Files\Vole` to it if you want to type `vole` yourself.

## 2. Write the configuration

`vole service install` requires every path in the configuration to be absolute:
a service starts in `%SystemRoot%\System32`, not in the directory you installed
from, so `data_dir = "./data"` would land somewhere nobody meant.

```powershell
New-Item -ItemType Directory -Force 'C:\ProgramData\Vole' | Out-Null
@'
data_dir = 'C:\ProgramData\Vole\data'
http_addr  = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "you@example.com"
ssh_addr = "0.0.0.0:2222"
'@ | Set-Content 'C:\ProgramData\Vole\vole.toml'
```

Windows has no privileged ports, so binding 80 and 443 needs no capability
change. Leave `ssh_listen` at its default `"tcp"`: the sshd front door is
unix-only for now, and clone URLs therefore carry `:2222`. Portless clone URLs
need that work first.

## 3. Initialize the instance and its first admin

Run these as the administrator who will own the instance. The service install
step below rewrites the files' access lists for the service account afterwards,
so the order matters only in that the instance must exist first.

```powershell
$cfg = 'C:\ProgramData\Vole\vole.toml'
& 'C:\Program Files\Vole\vole.exe' admin init --config $cfg
& 'C:\Program Files\Vole\vole.exe' admin --config $cfg account create admin `
    --key "$env:USERPROFILE\.ssh\id_ed25519.pub" --role admin
```

`init` also creates the `vole-instance` repository that holds instance
customization. It is local-only and never available over `--remote`.

## 4. Install the service (elevated)

```powershell
& 'C:\Program Files\Vole\vole.exe' service install --config 'C:\ProgramData\Vole\vole.toml'
& 'C:\Program Files\Vole\vole.exe' service start
& 'C:\Program Files\Vole\vole.exe' service status
```

`service install` registers a service named `Vole` that starts automatically
after a short delay, with recovery actions that restart it after a failure, and
runs as the virtual account `NT SERVICE\Vole`:

| What | Where |
|---|---|
| Service | `Vole`, runs `<exe> serve --config <path> --log-file <path>` |
| Account | `NT SERVICE\Vole` (`--account` for a domain account) |
| Data | the configured `data_dir` |
| Log | `<data_dir>\logs\serve.log` by default (`--log-file` to change it) |
| Event Log | source `Vole` in the Application log, for start and stop failures |

The install prepares the access lists the service account needs: the data
directory and everything already in it, the log directory, and read access to
the configuration file. The lists name only the service account,
`NT AUTHORITY\SYSTEM`, and `BUILTIN\Administrators`, and the service verifies
them again when it starts — an instance that cannot protect its secrets refuses
to serve them.

`service uninstall` stops and removes the service and leaves the data directory
and configuration in place. Removing those is a deliberate act.

## 5. Open the firewall (elevated)

The installer does not change firewall rules, the same way the Linux package
leaves your sshd alone.

```powershell
foreach ($p in 80, 443, 2222) {
    New-NetFirewallRule -Name "vole-$p" -DisplayName "Vole $p" `
        -Direction Inbound -Protocol TCP -LocalPort $p -Action Allow
}
```

Open 22 instead of 2222 only if you later put the system `sshd` in front of Vole.
Close 80 once ACME has issued the certificate if you terminate HTTPS only on 443.

## 6. Verify

```powershell
curl.exe -sS -o NUL -w "%{http_code}`n" https://forge.example.com/
& 'C:\Program Files\Vole\vole.exe' service status
Get-Content 'C:\ProgramData\Vole\data\logs\serve.log' -Tail 20
```

From your computer, enroll the admin and push something:

```sh
vole admin --remote ssh://git@forge.example.com:2222 account invite admin
vole admin --remote ssh://git@forge.example.com:2222 repo create demo
git clone ssh://git@forge.example.com:2222/demo.git
```

## Upgrading

```powershell
& 'C:\Program Files\Vole\vole.exe' service stop
Copy-Item .\vole.exe 'C:\Program Files\Vole\vole.exe' -Force
& 'C:\Program Files\Vole\vole.exe' service start
```

Database migrations run on start and cannot be rolled back by installing an
older binary, so [back up the instance](../operations.md#back-up-an-instance) first.
When the MSI exists this becomes an in-place upgrade; until then the binary is
the only thing replaced.

## What is not supported yet

- **The CI runner.** Container jobs need a container runtime; Windows containers
  and WSL2 are a different architecture rather than a port. The forge serves
  repositories and queues nothing it cannot build elsewhere.
- **The sshd front door** (`ssh_listen = "socket"`). It uses a unix-domain
  socket, `exec`, and file modes; the built-in listener is the supported mode.
- **Packaging, signing, and winget.** There is no MSI, no `install.ps1`, and no
  Authenticode signature yet; [#408](https://rodent.software/vole/n/408) is the
  plan.

## Troubleshooting

- The service did not start: `vole service status` prints its state and command
  line, and the Application event log has the error. Running the printed command
  in an elevated console shows the same failure on stderr.
- `access is denied` on the data directory: something other than
  `service install` changed the files' access lists. Re-run `service install` to
  rewrite them, or compare with `Get-Acl`.
- The service starts but git operations fail: `git.exe` is not on the machine
  `PATH`. Services read the machine environment, not a user's.
