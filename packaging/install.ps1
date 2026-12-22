<#
.SYNOPSIS
    Install Vole on Windows.

.DESCRIPTION
    The release publishes this file as install.ps1 and serves it at
    /<repository>/channels/<channel>/install.ps1. It downloads the release's MSI,
    checks it against the release's SHA256SUMS, and hands it to the Windows
    Installer, which installs the binary and registers the Vole service.

    Run it from an elevated PowerShell. The MSI is not Authenticode-signed yet,
    so the strongest check available here is the checksum list fetched from the
    same HTTPS origin as the MSI.

.PARAMETER Channel
    Release channel to follow. Default: stable.

.PARAMETER Version
    Install a pinned release instead of following a channel, for example v0.2.0.

.PARAMETER BaseUrl
    Origin that serves the release. Default: https://rodent.software/vole.

.PARAMETER LogPath
    Write the Windows Installer log to this file instead of a temporary one.

.PARAMETER DryRun
    Print the plan and exit without downloading or installing anything.

.EXAMPLE
    Invoke-WebRequest https://rodent.software/vole/channels/stable/install.ps1 -OutFile install.ps1
    .\install.ps1

.EXAMPLE
    .\install.ps1 -Version v0.2.0 -DryRun
#>
[CmdletBinding()]
param(
    [string] $Channel = 'stable',
    [string] $Version,
    [string] $BaseUrl = 'https://rodent.software/vole',
    [string] $LogPath,
    [switch] $DryRun,
    [switch] $Help
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$MsiName = 'vole-windows-amd64.msi'

function Stop-WithError([string] $Message) {
    [Console]::Error.WriteLine("vole-install: $Message")
    exit 1
}

function Show-Usage {
    @'
Install Vole on Windows.

Usage: install.ps1 [options]

Options:
  -Channel <name>   follow this release channel (default: stable)
  -Version <tag>    install a pinned release, for example v0.2.0
  -BaseUrl <url>    origin that serves the release
                    (default: https://rodent.software/vole)
  -LogPath <file>   write the Windows Installer log here
  -DryRun           print the plan, change nothing
  -Help             show this help

The script needs an elevated PowerShell. It downloads the release's MSI, checks
it against the release's SHA256SUMS, and lets the Windows Installer install the
binary and register the Vole service. `vole service install` writes the
configuration on first use, and neither the configuration nor the instance's data
is part of the package, so uninstalling leaves both in place.
'@ | Write-Output
}

if ($Help) {
    Show-Usage
    exit 0
}

if ($Version) {
    $tag = $Version
    if (-not $tag.StartsWith('v')) {
        $tag = "v$tag"
    }
    $base = "$BaseUrl/releases/$tag/artifacts"
}
else {
    $base = "$BaseUrl/channels/$Channel"
}

if ($DryRun) {
    Write-Output "would install from $base"
    Write-Output "would check $MsiName against $base/SHA256SUMS"
    Write-Output "would run: msiexec /i $MsiName /qn /norestart"
    exit 0
}

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Stop-WithError 'run this from an elevated PowerShell (Run as administrator)'
}

$work = Join-Path ([IO.Path]::GetTempPath()) ("vole-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
$keepWork = $false
$installerLog = $LogPath
if (-not $installerLog) {
    $installerLog = Join-Path $work 'install.log'
}

try {
    Write-Output "installing Vole from $base"

    $sums = Join-Path $work 'SHA256SUMS'
    try {
        Invoke-WebRequest -Uri "$base/SHA256SUMS" -OutFile $sums -UseBasicParsing
    }
    catch {
        Stop-WithError "cannot download `"$base/SHA256SUMS`": $($_.Exception.Message)"
    }

    # SHA256SUMS is `<sha256>  <name>`. Finding the MSI's line instead of guessing
    # its name means a release that stopped shipping one fails here, with the
    # reason, rather than as a 404 below.
    $pattern = '^\s*([0-9a-fA-F]{64})\s+\*?' + [regex]::Escape($MsiName) + '\s*$'
    $entry = Select-String -Path $sums -Pattern $pattern | Select-Object -First 1
    if (-not $entry) {
        $message = "$base publishes no $MsiName." + [Environment]::NewLine +
            'Pre-release releases have no MSI yet; install the binary from the release instead:' + [Environment]::NewLine +
            "  $base/vole-windows-amd64.exe"
        Stop-WithError $message
    }
    $expected = $entry.Matches[0].Groups[1].Value.ToLowerInvariant()

    $msi = Join-Path $work $MsiName
    try {
        Invoke-WebRequest -Uri "$base/$MsiName" -OutFile $msi -UseBasicParsing
    }
    catch {
        Stop-WithError "cannot download `"$base/$MsiName`": $($_.Exception.Message)"
    }

    $actual = (Get-FileHash -Path $msi -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actual -ne $expected) {
        Stop-WithError "checksum mismatch for ${MsiName}: expected $expected, got $actual"
    }

    $arguments = @('/i', "`"$msi`"", '/qn', '/norestart', '/l*v', "`"$installerLog`"")
    $installer = Start-Process -FilePath msiexec.exe -ArgumentList $arguments -Wait -PassThru
    switch ($installer.ExitCode) {
        0 { $keepWork = $false }
        3010 { $keepWork = $false; Write-Output 'installed; a restart is required to finish' }
        1641 { $keepWork = $false; Write-Output 'installed; Windows is restarting' }
        default {
            $keepWork = $true
            Stop-WithError "the installer failed with exit code $($installer.ExitCode); log: $installerLog"
        }
    }

    Write-Output ''
    Write-Output 'Vole is installed as the Vole service.'
    Write-Output 'It starts automatically after a short delay, and restarts after a failure.'
    Write-Output ''
    Write-Output 'next:'
    Write-Output '  & "C:\Program Files\Vole\vole.exe" service status'
    $config = Join-Path $env:ProgramData 'Vole\vole.toml'
    Write-Output ('  edit "' + $config + '" to set public_url and HTTPS')
    Write-Output ('  & "C:\Program Files\Vole\vole.exe" admin --config "' + $config + '" account invite <name>')
    Write-Output '  open 22, 80, and 443 in Windows Firewall as needed (and 2222 if port 22 is in use); see docs/deploy/windows.md'
}
finally {
    if (-not $keepWork -and -not $LogPath) {
        Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
    }
}
