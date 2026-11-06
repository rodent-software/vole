#!/usr/bin/env python3
"""Fail when a file under deploy/ would break someone's first deployment.

The deployment files are the ones nobody runs before a user does: a cloud-init
template with a stray placeholder, a boot script with a shell syntax error, or a
compose file pointing at a path that is not there all fail on somebody's first
boot, minutes after they spent money on a machine.

What is checked:

- every YAML file under deploy/ parses;
- deploy/cloud-init/vole.yaml renders with the placeholder list that
  deploy/cloud-init/render.sh uses, and no placeholder is left behind;
- the rendered user data is a cloud-config document with the files it promises;
- the boot script, the container entrypoint, and the render script are valid
  `sh`, and the scripts are executable.

Terraform is checked with `terraform fmt -check` in the workflow, because it needs
the tool; this file only needs python3 and PyYAML.
"""

import os
import re
import subprocess
import sys

import yaml

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DEPLOY = os.path.join(ROOT, "deploy")

# Values with the right shapes: a bare name, a real looking ed25519 key, an https
# URL, and a date-free instance name. They are never used against anything.
SAMPLE = {
    "hostname": "forge.example.com",
    "admin_account": "admin",
    "admin_ssh_key": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl admin@example.com",
    "admin_email": "admin@example.com",
    "instance_name": "Example Forge",
    "tls_mode": "acme",
    "vole_package_url": "https://forge.example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb",
}


def fail(message, where=""):
    print(f"{where}: {message}" if where else message, file=sys.stderr)
    return 1


def check_yaml_files():
    bad = 0
    for root, dirs, files in os.walk(DEPLOY):
        dirs[:] = [d for d in dirs if d != ".terraform"]
        for name in files:
            if not name.endswith((".yaml", ".yml")):
                continue
            path = os.path.join(root, name)
            with open(path, encoding="utf-8") as f:
                try:
                    yaml.safe_load(f)
                except yaml.YAMLError as err:
                    bad |= fail(f"not valid YAML: {err}", os.path.relpath(path, ROOT))
    return bad


def placeholders():
    """The placeholder names, taken from the one place that lists them."""
    path = os.path.join(DEPLOY, "cloud-init", "render.sh")
    with open(path, encoding="utf-8") as f:
        text = f.read()
    match = re.search(r"^placeholder_list='([^']*)'", text, re.MULTILINE)
    if not match:
        raise SystemExit(f"{path}: no placeholder_list line")
    return re.findall(r"\$\{(\w+)\}", match.group(1))


def render():
    names = placeholders()
    missing = [n for n in names if n not in SAMPLE]
    if missing:
        raise SystemExit(f"render.sh names placeholders with no sample value: {missing}")
    path = os.path.join(DEPLOY, "cloud-init", "vole.yaml")
    with open(path, encoding="utf-8") as f:
        text = f.read()
    for name in names:
        text = text.replace("${" + name + "}", SAMPLE[name])
    return text


def check_cloud_init():
    bad = 0
    rendered = render()
    if not rendered.startswith("#cloud-config"):
        bad |= fail("the first line must be #cloud-config", "deploy/cloud-init/vole.yaml")

    left = re.findall(r"\$\{\w+\}", rendered)
    if left:
        bad |= fail(f"placeholders left after rendering: {sorted(set(left))}", "deploy/cloud-init/vole.yaml")

    doc = yaml.safe_load(rendered)
    if not isinstance(doc, dict):
        return bad | fail("the document is not a mapping", "deploy/cloud-init/vole.yaml")

    for key in ("hostname", "packages", "write_files", "runcmd"):
        if key not in doc:
            bad |= fail(f"missing {key}", "deploy/cloud-init/vole.yaml")

    if SAMPLE["hostname"] != doc.get("hostname"):
        bad |= fail("hostname was not substituted", "deploy/cloud-init/vole.yaml")

    files = {f.get("path"): f for f in doc.get("write_files") or []}
    for wanted in ("/opt/vole-deploy/vole.acme.toml", "/opt/vole-deploy/vole.proxy.toml",
                   "/opt/vole-deploy/bind.conf", "/opt/vole-deploy/admin.pub",
                   "/usr/local/sbin/vole-first-boot"):
        if wanted not in files:
            bad |= fail(f"no write_files entry for {wanted}", "deploy/cloud-init/vole.yaml")

    # A public key is not a secret, and the boot script reads it as the vole user.
    key_mode = files.get("/opt/vole-deploy/admin.pub", {}).get("permissions")
    if key_mode not in ("0644", "0444", "0640", "0440", "0600"):
        bad |= fail(f"admin.pub permissions {key_mode!r} is not a literal mode", "deploy/cloud-init/vole.yaml")

    script = files.get("/usr/local/sbin/vole-first-boot", {}).get("content")
    if not script:
        return bad | fail("the boot script has no content", "deploy/cloud-init/vole.yaml")

    # The configuration the script installs has to be the one that was written,
    # chosen by the mode rather than hardcoded to one of them.
    if 'vole.$TLS_MODE.toml" /etc/vole/vole.toml' not in script:
        bad |= fail("the boot script does not install the configuration the mode names", "deploy/cloud-init/vole.yaml")
    if "TLS_MODE='" not in script:
        bad |= fail("the boot script does not assign TLS_MODE", "deploy/cloud-init/vole.yaml")

    bad |= check_sh(script, "deploy/cloud-init/vole.yaml (boot script)")
    return bad


def check_sh(text, where):
    result = subprocess.run(["sh", "-n"], input=text, text=True, capture_output=True)
    if result.returncode != 0:
        return fail(result.stderr.strip(), where)
    return 0


def check_scripts():
    bad = 0
    for rel in ("cloud-init/render.sh", "docker/entrypoint.sh"):
        path = os.path.join(DEPLOY, rel)
        if not os.path.exists(path):
            bad |= fail("missing", f"deploy/{rel}")
            continue
        if not os.access(path, os.X_OK):
            bad |= fail("is not executable", f"deploy/{rel}")
        with open(path, encoding="utf-8") as f:
            bad |= check_sh(f.read(), f"deploy/{rel}")
    return bad


def check_container():
    bad = 0
    compose_path = os.path.join(DEPLOY, "docker", "compose.yaml")
    with open(compose_path, encoding="utf-8") as f:
        compose = yaml.safe_load(f)
    service = (compose.get("services") or {}).get("vole") or {}
    build = service.get("build") or {}
    if not build:
        return fail("no vole service with a build", "deploy/docker/compose.yaml")

    context = os.path.normpath(os.path.join(os.path.dirname(compose_path), build.get("context", ".")))
    dockerfile = os.path.normpath(os.path.join(context, build.get("dockerfile", "Dockerfile")))
    if not os.path.exists(dockerfile):
        bad |= fail(f"the build names {dockerfile}, which does not exist", "deploy/docker/compose.yaml")

    # Every COPY in the Dockerfile has to name something in the build context,
    # because a missing file fails the build minutes in.
    with open(dockerfile, encoding="utf-8") as f:
        for line in f:
            match = re.match(r"\s*COPY\s+(?!--from)(\S+)\s+\S+", line)
            if not match:
                continue
            source = os.path.join(context, match.group(1))
            if "*" not in match.group(1) and not os.path.exists(source):
                bad |= fail(f"COPY {match.group(1)} is not in the build context", "deploy/docker/Dockerfile")

    if not (service.get("volumes") or []):
        bad |= fail("no volume; the instance would not survive a restart", "deploy/docker/compose.yaml")
    return bad


def main():
    bad = 0
    bad |= check_yaml_files()
    bad |= check_cloud_init()
    bad |= check_scripts()
    bad |= check_container()
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
