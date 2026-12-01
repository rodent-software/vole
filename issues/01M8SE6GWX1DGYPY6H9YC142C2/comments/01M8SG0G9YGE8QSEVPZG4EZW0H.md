---
author: keenan
created: 2026-12-01T19:06:24Z
reply_to: ""
---
Tooling findings: WiX cannot build MSIs in the Linux release image

Measured while starting the MSI, before writing packaging files. Both findings
were reproduced on this machine and the second on the Server Core guest.

## WiX (v5.0.2 and v6.0.2) cannot build an MSI on Linux

The dotnet tool runs, but it prints
`The WiX Toolset only supports Windows ... All behavior after this point is
undefined`, and the first `<Directory Name="...">` fails:

```
error WIX0389: The Directory/@Name attribute's value, 'Vole', is not a relative path.
```

The cause is in WiX's own source: relative-path attributes are canonicalized
against a hardcoded `C:\` (`ParseHelper.cs` → `BundleValidator.GetCanonicalRelativePath`,
which does `Path.GetFullPath(@"C:\" + path)` and requires the result to start with
`C:\`). On Linux that never holds, so every directory name is rejected. There is
no flag or environment variable to change it; only Windows is supported. So WiX
in the release image would need Wine plus a Windows .NET runtime, which is not a
release dependency worth taking.

## wixl 0.101 (Debian bookworm, separate `wixl` package) does build working MSIs

A file-only probe package built with wixl installs, major-upgrades from 1.0.0 to
1.0.1 (one ARP entry, no downgrade error), and uninstalls on the guest. It is the
WiX v3 schema, so it is not the WiX v4+ source the issue assumes.

What wixl 0.101 does **not** support, with the ones that matter first:

| Feature | Behaviour |
|---|---|
| `Component/@Permanent`, `@NeverOverwrite` | **silently ignored** (component attributes stay 0); the probe's `%ProgramData%` config and data directory were deleted on uninstall |
| `MajorUpgrade/@Schedule`, `@AllowSameVersionUpgrades` | rejected/ignored by 0.101; upgrade still works, but pre-release and final MSIs share a version |
| `Package/@Platform` | rejected; use `wixl -a x64` |
| `Environment` under `Component` | `unhandled child Component node Environment`; no PATH entry |
| `Execute="rollback"` | written as a normal deferred CA (type 0x852), so it cannot be used as a rollback action |

The silent `Permanent`/`NeverOverwrite` loss is the dangerous one: an MSI-owned
config file would vanish on uninstall, so the design has to stop owning it.

## Options

1. **wixl in the release image, with adaptations.** The Linux-only, reproducible
   release stays intact. Adaptations: `vole service install` writes a default
   `%ProgramData%\Vole\vole.toml` when the file is missing (so the configuration
   and data are not MSI-owned and survive uninstall), no PATH entry, no rollback
   CA, and pre-release MSIs share a ProductVersion. The MSI still installs,
   starts, upgrades, and uninstalls the service via the binary's own commands.
2. **Build the MSI with WiX on Windows.** Keeps the v4+ source and every feature,
   but the release workflow can no longer produce the whole release on a Linux
   runner: it becomes a maintainer step on Windows, and `SHA256SUMS` would have to
   be regenerated and re-signed after the MSI is attached.
3. **Defer the MSI.** Ship `install.ps1` and a zip now (binary, docs, service
   install), and add the MSI when a Windows build path exists.

Recommendation: (1) if an MSI is needed in the next release, (3) if a script is
enough for now. Either keeps the release honest; (2) trades the release
invariant for the tool.
