#!/usr/bin/env python3
"""Fail when something this repository ships may not be shipped.

`vole workflow run verify` and the release run build a bill of materials first,
then call this:

    python3 scripts/check-licenses.py bom.json

Two inventories are checked, because they arrive by different routes.

Go modules have metadata, so the scanner reports a license for each one and this
script compares it against `licenses.toml`. A module with no detected license is a
failure, not a pass: unknown is not permission.

Vendored browser assets have no metadata at all, so `NOTICE` is their inventory.
Every license file beside an asset must be named there, and every license file
`NOTICE` names must exist. Checking one direction only lets a new asset in
unnoticed, which is how the confetti library arrived.
"""

import json
import os
import re
import sys
import tomllib

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
STATIC = os.path.join(ROOT, "server", "web", "static")
ALLOWLIST = os.path.join(ROOT, "licenses.toml")
NOTICE = os.path.join(ROOT, "NOTICE")

# A license file a vendored asset carries beside it: htmx.LICENSE, prism.LICENSE,
# and the fonts' OFL-*.txt.
LICENSE_FILE = re.compile(r"(?:^|/)[\w.-]*LICENSE[\w.-]*$|(?:^|/)OFL-[\w.-]+\.txt$")


def module_findings(bom: dict) -> tuple[list[str], list[str]]:
    """Compare every linked module's license against the allowlist."""
    with open(ALLOWLIST, encoding="utf-8") as f:
        allowed = tomllib.loads(f.read())["modules"]
    findings, seen = [], []
    for component in bom.get("components", []):
        name = component.get("name") or "?"
        # The standard library ships with the toolchain. Its license is the
        # toolchain's, not a dependency this project chose.
        if name == "std":
            continue
        licenses = (component.get("evidence") or {}).get("licenses") or component.get("licenses") or []
        if not licenses:
            findings.append(f"{name}: no license detected, so it cannot be allowed")
            continue
        for entry in licenses:
            # A compound license arrives as an expression rather than an id; it
            # has to be allowed as a whole, because reading "MIT OR GPL-3.0" as
            # MIT would be exactly the mistake this check exists to catch.
            identifier = entry.get("expression") or (entry.get("license") or {}).get("id")
            if not identifier:
                findings.append(f"{name}: a license entry this check cannot read")
                continue
            seen.append(identifier)
            if identifier not in allowed:
                findings.append(f"{name}: {identifier} is not in licenses.toml")
    return findings, sorted(set(seen))


def asset_findings() -> list[str]:
    """Check NOTICE against the license files beside the vendored assets."""
    with open(NOTICE, encoding="utf-8") as f:
        notice = f.read()
    findings = []
    for root, dirs, files in os.walk(STATIC):
        dirs.sort()
        for name in sorted(files):
            path = os.path.join(root, name)
            relative = os.path.relpath(path, ROOT).replace(os.sep, "/")
            if not LICENSE_FILE.search(relative):
                continue
            if relative not in notice:
                findings.append(f"{relative}: not named in NOTICE")
    # The suffix stops at the identifier, so the full stop that ends the sentence
    # in NOTICE is not read as part of the path.
    named = set(re.findall(r"[\w./-]*?(?:LICENSE[\w-]*|OFL-[\w-]+\.txt)", notice))
    for path in sorted(named):
        if not os.path.isfile(os.path.join(ROOT, path)):
            findings.append(f"NOTICE names {path}, which does not exist")
    return findings


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: check-licenses.py <sbom.json>", file=sys.stderr)
        return 2
    try:
        with open(argv[1], encoding="utf-8") as f:
            bom = json.load(f)
    except OSError as err:
        print(f"{argv[1]}: {err.strerror}; generate it with cyclonedx-gomod first", file=sys.stderr)
        return 2
    except json.JSONDecodeError as err:
        print(f"{argv[1]}: not a bill of materials: {err}", file=sys.stderr)
        return 2

    findings, seen = module_findings(bom)
    findings += asset_findings()
    if findings:
        print("\n".join(findings))
        return 1
    modules = [c for c in bom.get("components", []) if c.get("name") != "std"]
    print(f"{len(modules)} modules ({', '.join(seen)}); NOTICE matches the assets")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
