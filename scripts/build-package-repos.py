#!/usr/bin/env python3
"""Turn a release's packages into the repositories apt and dnf read.

`vole release attach` publishes a directory tree, and a channel gives one URL
that follows a release, but neither is a repository on its own: apt reads a flat
`Packages` file and the `Release` that hashes it, while dnf reads
`repodata/repomd.xml`. This script takes the `.deb` and `.rpm` files the release
workflow just built and writes both trees beside them:

    dist/apt/   vole_<version>-1_<arch>.deb, Packages, Packages.gz, Release
    dist/yum/   vole-<version>-1.<rpmarch>.rpm, repodata/

The release attaches `dist`, so the release root keeps the binaries, the SBOM,
and SHA256SUMS beside `apt/` and `yum/`. A channel then makes one stable URL:

    deb [trusted=yes] https://host/repo/channels/stable/apt ./
    baseurl=https://host/repo/channels/stable/yum/

Both trees are byte-for-byte reproducible from a tag. `--epoch` is the tag's
commit time, and it supplies the `Date` in `Release`, the timestamps in
`repomd.xml`, and the copied packages' mtimes, which createrepo_c records as
each package's file time. The `Packages` stanzas are sorted rather than left in
directory order, and `Packages.gz` is written without a filename or clock in its
header.

It needs dpkg-dev (dpkg-scanpackages) and createrepo-c (createrepo_c), which the
release and verify images install. Nothing here signs anything: Vole does not
sign release artifacts yet, so the installation docs tell clients to trust the
host and to verify SHA256SUMS where that matters.
"""

import argparse
import email.utils
import gzip
import hashlib
import os
import shutil
import subprocess
import sys
import time
import xml.etree.ElementTree as ET
from pathlib import Path

# The architecture names differ between the two formats: nfpm writes Debian's
# `amd64` and RPM's `x86_64` for the same build.
DEB_ARCH = {"amd64": "amd64", "arm64": "arm64"}
RPM_ARCH = {"amd64": "x86_64", "arm64": "aarch64"}

REPOMD_NS = {"r": "http://linux.duke.edu/metadata/repo"}


def digest(name: str, data: bytes) -> str:
    return hashlib.new(name, data, usedforsecurity=False).hexdigest()


def stanza_key(stanza: str) -> tuple[str, str, str]:
    """Order stanzas by the fields a Packages file is read by.

    dpkg-scanpackages emits stanzas in directory order, which is not stable
    across machines. Sorting by package, architecture, and version makes one tag
    produce one file.
    """
    fields = {}
    for line in stanza.splitlines():
        if line.startswith((" ", "\t")):
            continue  # a continuation line of a value such as Description
        name, _, value = line.partition(":")
        fields[name] = value.strip()
    return fields.get("Package", ""), fields.get("Architecture", ""), fields.get("Version", "")


def write_apt(apt: Path, debs: list[tuple[Path, str]], epoch: int) -> None:
    """Write Packages, Packages.gz, and Release for a flat Debian repository."""
    out = subprocess.run(
        ["dpkg-scanpackages", "--multiversion", "."],
        cwd=apt,
        check=True,
        capture_output=True,
        text=True,
    )
    stanzas = [s for s in out.stdout.strip().split("\n\n") if s.strip()]
    if len(stanzas) != len(debs):
        sys.exit(
            f"dpkg-scanpackages described {len(stanzas)} package(s), "
            f"but {len(debs)} were copied"
        )
    stanzas.sort(key=stanza_key)
    # dpkg-scanpackages writes the path relative to the repository root as
    # "./name.deb". A client concatenates it to the source URL, so the leading
    # dot segment only asks the server to normalise the path; the base name is
    # the same file and resolves without a redirect.
    stanzas = [
        "\n".join(
            "Filename: " + line[len("Filename: ./"):]
            if line.startswith("Filename: ./")
            else line
            for line in stanza.splitlines()
        )
        for stanza in stanzas
    ]
    packages = ("\n\n".join(stanzas) + "\n").encode()
    (apt / "Packages").write_bytes(packages)
    # mtime=0 keeps the clock (and the filename) out of the gzip header.
    (apt / "Packages.gz").write_bytes(gzip.compress(packages, compresslevel=9, mtime=0))

    # apt reads the hashes from Release and refuses a Packages file that does
    # not match, so a truncated download or a half-written metadata file fails
    # before it reaches a system.
    lines = [
        "Origin: Vole",
        "Label: Vole",
        "Suite: vole",
        "Codename: vole",
        f"Date: {email.utils.formatdate(epoch, usegmt=True)}",
        "Architectures: " + " ".join(sorted(arch for _, arch in debs)),
        "Components: main",
        "Description: Vole packages",
    ]
    for label, name in (("MD5Sum", "md5"), ("SHA1", "sha1"), ("SHA256", "sha256")):
        lines.append(f"{label}:")
        for member in ("Packages", "Packages.gz"):
            data = (apt / member).read_bytes()
            lines.append(f" {digest(name, data)} {len(data):16d} {member}")
    (apt / "Release").write_text("\n".join(lines) + "\n", encoding="utf-8")


def write_yum(yum: Path, epoch: int) -> None:
    """Write repodata for an RPM repository with a pinned revision and clock."""
    subprocess.run(
        [
            "createrepo_c",
            "--quiet",
            "--no-database",
            "--revision", str(epoch),
            # The revision is an epoch because this flag says so; it is the tag's
            # commit time, which is also what the packages carry.
            "--set-timestamp-to-revision",
            ".",
        ],
        cwd=yum,
        check=True,
    )
    repomd = yum / "repodata" / "repomd.xml"
    if not repomd.is_file():
        sys.exit("createrepo_c produced no repodata/repomd.xml")
    # A location that names a missing file is a repository dnf cannot install
    # from, and the error would surface on a user's machine after the tag was
    # pushed. Every referenced file is in the tree this release publishes.
    for location in ET.parse(repomd).getroot().findall(".//r:location", REPOMD_NS):
        href = location.get("href", "")
        if not (yum / href).is_file():
            sys.exit(f"repomd.xml names a file that is not in the tree: {href}")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--dist", default="dist", help="directory holding the built packages (default: dist)")
    parser.add_argument("--version", required=True, help="release version without the leading v, as nfpm was given it")
    parser.add_argument(
        "--epoch",
        type=int,
        default=int(os.environ.get("SOURCE_DATE_EPOCH") or time.time()),
        help="tag commit time in seconds (default: SOURCE_DATE_EPOCH, else the clock)",
    )
    parser.add_argument(
        "--arch",
        action="append",
        choices=sorted(DEB_ARCH),
        dest="architectures",
        help="architecture to publish; repeatable (default: amd64 and arm64)",
    )
    args = parser.parse_args()
    architectures = args.architectures or sorted(DEB_ARCH)

    for tool in ("dpkg-scanpackages", "createrepo_c"):
        if shutil.which(tool) is None:
            sys.exit(
                f"{tool} is not installed; the workflow images carry "
                "dpkg-dev and createrepo-c, which provide both tools"
            )

    dist = Path(args.dist).resolve()
    if not dist.is_dir():
        sys.exit(f"{args.dist} is not a directory")
    # nfpm rewrites a prerelease hyphen to a tilde for both formats, so a tag
    # v0.3.0-rc1 builds vole_0.3.0~rc1-1_amd64.deb.
    package_version = args.version.replace("-", "~")
    apt = dist / "apt"
    yum = dist / "yum"

    # A package missing here would publish a repository that cannot install the
    # release on the architecture it names, and a tag cannot be rebuilt.
    deb_sources = [
        (dist / f"vole_{package_version}-1_{DEB_ARCH[arch]}.deb", arch)
        for arch in architectures
    ]
    rpm_sources = [
        dist / f"vole-{package_version}-1.{RPM_ARCH[arch]}.rpm"
        for arch in architectures
    ]
    missing = [str(path) for path, _ in deb_sources if not path.is_file()]
    missing += [str(path) for path in rpm_sources if not path.is_file()]
    if missing:
        sys.exit("the packages for this release are not in " + args.dist + ":\n  " + "\n  ".join(missing))

    for directory in (apt, yum):
        if directory.is_dir():
            shutil.rmtree(directory)
        directory.mkdir(parents=True)

    debs = []
    for source, arch in deb_sources:
        destination = apt / source.name
        shutil.copyfile(source, destination)
        destination.chmod(0o644)
        os.utime(destination, (args.epoch, args.epoch))
        debs.append((destination, arch))

    for source in rpm_sources:
        destination = yum / source.name
        shutil.copyfile(source, destination)
        destination.chmod(0o644)
        # createrepo_c records this as the package's file time in primary.xml.
        os.utime(destination, (args.epoch, args.epoch))

    write_apt(apt, debs, args.epoch)
    write_yum(yum, args.epoch)

    print(
        f"apt: {len(debs)} package(s) in {apt}\n"
        f"yum: {len(architectures)} package(s) in {yum}"
    )


if __name__ == "__main__":
    main()
