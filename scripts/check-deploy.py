#!/usr/bin/env python3
"""Fail when a file under deploy/ would break someone's first deployment.

The deployment files are the ones nobody runs before a user does: a cloud-init
template with a stray placeholder, or a boot script with a shell syntax error,
fails on somebody's first boot, minutes after they spent money on a machine.

What is checked:

- every YAML file under deploy/ parses;
- each cloud-init template renders with the placeholder list that
  deploy/cloud-init/render.sh uses for it, and no placeholder is left behind;
- the rendered user data is a cloud-config document with the files it promises,
  and its boot script is valid `sh`;
- the packaged runner unit, its argument file, and the template that configures
  them agree on the names, because three files agreeing by memory is how a
  runner ends up enabled but idle.

It needs python3 and PyYAML, and nothing else: no container runtime, no cloud
credentials, and no network.
"""

import os
import re
import subprocess
import sys

import yaml

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DEPLOY = os.path.join(ROOT, "deploy")

# Values with the right shapes: a bare name, a real looking ed25519 key, an
# https URL, and a plain instance name. They are never used against anything.
SAMPLE = {
    "hostname": "forge.example.com",
    "admin_account": "admin",
    "admin_ssh_key": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl admin@example.com",
    "admin_email": "admin@example.com",
    "instance_name": "Example Forge",
    "tls_mode": "acme",
    "vole_package_url": "https://rodent.software/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb",
    "runner_hostname": "vole-runner",
    "forge_host": "forge.example.com",
    "runner_runtime": "podman",
    "runner_network": "bridge",
    "runner_dir": "/var/lib/vole-runner",
    "runner_jobs": "--jobs 2",
    "runner_memory": "4G",
    "runner_pids": "2048",
    "runner_tmpfs": "1G",
    "runner_disk_reserve": "2G",
    "runner_labels": "--label linux --label amd64",
}

# What each template has to produce. The files are the contract between the
# template and the script that installs them.
TEMPLATES = {
    "vole.yaml": {
        "files": [
            "/opt/vole-deploy/vole.acme.toml",
            "/opt/vole-deploy/vole.proxy.toml",
            "/opt/vole-deploy/bind.conf",
            "/opt/vole-deploy/admin.pub",
            "/usr/local/sbin/vole-first-boot",
        ],
        "scripts": ["/usr/local/sbin/vole-first-boot"],
    },
    "runner.yaml": {
        "files": [
            "/opt/vole-runner/runner.env",
            "/usr/local/sbin/vole-runner-first-boot",
        ],
        "scripts": ["/usr/local/sbin/vole-runner-first-boot"],
    },
}


def fail(message, where=""):
    print(f"{where}: {message}" if where else message, file=sys.stderr)
    return 1


def check_yaml_files():
    bad = 0
    for root, dirs, files in os.walk(DEPLOY):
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


def placeholder_lists():
    """The placeholders per template, taken from the one place that lists them.

    render.sh names the template and then the placeholders it substitutes, so
    that line is the contract between the script and the file.
    """
    path = os.path.join(DEPLOY, "cloud-init", "render.sh")
    with open(path, encoding="utf-8") as f:
        text = f.read()
    lists = {}
    for match in re.finditer(r"^\s*render (\S+\.yaml) (.+)$", text, re.MULTILINE):
        lists[match.group(1)] = match.group(2).split()
    if not lists:
        raise SystemExit(f"{path}: no render lines naming a template")
    return lists


def render(template, names):
    missing = [n for n in names if n not in SAMPLE]
    if missing:
        raise SystemExit(f"render.sh names placeholders with no sample value: {missing}")
    path = os.path.join(DEPLOY, "cloud-init", template)
    with open(path, encoding="utf-8") as f:
        text = f.read()
    for name in names:
        text = text.replace("${" + name + "}", SAMPLE[name])
    return text


def check_cloud_init(template, names):
    bad = 0
    where = f"deploy/cloud-init/{template}"
    rendered = render(template, names)

    if not rendered.startswith("#cloud-config"):
        bad |= fail("the first line must be #cloud-config", where)

    left = re.findall(r"\$\{\w+\}", rendered)
    if left:
        bad |= fail(f"placeholders left after rendering: {sorted(set(left))}", where)

    doc = yaml.safe_load(rendered)
    if not isinstance(doc, dict):
        return bad | fail("the document is not a mapping", where)

    for key in ("hostname", "packages", "write_files", "runcmd"):
        if key not in doc:
            bad |= fail(f"missing {key}", where)

    if doc.get("hostname") not in (SAMPLE["hostname"], SAMPLE["runner_hostname"]):
        bad |= fail("hostname was not substituted", where)

    files = {f.get("path"): f for f in doc.get("write_files") or []}
    for wanted in TEMPLATES[template]["files"]:
        if wanted not in files:
            bad |= fail(f"no write_files entry for {wanted}", where)

    for path in TEMPLATES[template]["files"]:
        mode = files.get(path, {}).get("permissions")
        if not isinstance(mode, str) or not re.fullmatch(r"0[0-7]{3}", mode):
            bad |= fail(f"{path} permissions {mode!r} is not a literal mode", where)

    for path in TEMPLATES[template]["scripts"]:
        script = files.get(path, {}).get("content")
        if not script:
            bad |= fail(f"{path} has no content", where)
            continue
        bad |= check_sh(script, f"{where} ({os.path.basename(path)})")

    return bad


def check_vole_template(names):
    """The forge template's two configurations, and which one the script installs."""
    bad = 0
    where = "deploy/cloud-init/vole.yaml"
    doc = yaml.safe_load(render("vole.yaml", names))
    files = {f.get("path"): f for f in doc.get("write_files") or []}

    # A public key is not a secret, and the boot script reads it as the vole user.
    if files.get("/opt/vole-deploy/admin.pub", {}).get("permissions") not in ("0644", "0444", "0640", "0440"):
        bad |= fail("admin.pub must be readable by the account that registers it", where)

    script = files.get("/usr/local/sbin/vole-first-boot", {}).get("content", "")
    # The configuration the script installs has to be chosen by the mode, not
    # hardcoded to one of them.
    if 'vole.$TLS_MODE.toml" /etc/vole/vole.toml' not in script:
        bad |= fail("the boot script does not install the configuration the mode names", where)
    if "TLS_MODE='" not in script:
        bad |= fail("the boot script does not assign TLS_MODE", where)
    return bad


def check_runner_template(names):
    """The runner template, the packaged unit, and the argument file agree.

    Three files describe one runner by hand: the template writes its arguments,
    the unit reads them, and the package ships the example the operator copies.
    A name that drifts between them leaves a machine enabled and idle. The same
    goes for the two runtime drop-ins and the one sandbox setting that lets a
    rootless runtime map the caller into a container: a machine that loses any of
    them takes a job and fails it before a step runs.
    """
    bad = 0
    where = "deploy/cloud-init/runner.yaml"
    doc = yaml.safe_load(render("runner.yaml", names))
    files = {f.get("path"): f for f in doc.get("write_files") or []}

    env = files.get("/opt/vole-runner/runner.env", {}).get("content", "")
    args = [line for line in env.splitlines() if line.startswith("VOLE_RUNNER_ARGS=")]
    if len(args) != 1:
        return fail("runner.env must set VOLE_RUNNER_ARGS exactly once", where)
    if f"--remote ssh://git@{SAMPLE['forge_host']}:2222" not in args[0]:
        bad |= fail("VOLE_RUNNER_ARGS does not point at the instance", where)
    if SAMPLE["runner_labels"] not in args[0]:
        bad |= fail("VOLE_RUNNER_ARGS does not carry the labels", where)
    if SAMPLE["runner_jobs"] not in args[0]:
        bad |= fail("VOLE_RUNNER_ARGS does not carry the job count", where)
    # A runner built from this file must come up with finite limits. The container
    # limits are the operator's settings, and a machine with none is one job away from
    # being out of service for every repository it serves (#211).
    for flag, value in (("--container-memory", "4G"), ("--container-pids", "2048"),
                        ("--container-tmpfs", "1G"), ("--disk-reserve", "2G")):
        if f"{flag} {value}" not in args[0]:
            bad |= fail(f"VOLE_RUNNER_ARGS does not set {flag}", where)

    script = files.get("/usr/local/sbin/vole-runner-first-boot", {}).get("content", "")
    for needed in ("install -m 0640 /opt/vole-runner/runner.env /etc/vole/runner.env",
                   "systemctl enable vole-runner",
                   "/etc/vole/runner_known_hosts"):
        if needed not in script:
            bad |= fail(f"the boot script never mentions {needed!r}", where)
    if "--known-hosts /etc/vole/runner_known_hosts" not in args[0]:
        bad |= fail("the runner checks a different known_hosts than the script pins", where)

    unit = read("packaging/systemd/vole-runner.service")
    if "ExecStart=/usr/bin/vole runner $VOLE_RUNNER_ARGS" not in unit:
        bad |= fail("the unit does not run the runner with VOLE_RUNNER_ARGS",
                    "packaging/systemd/vole-runner.service")
    if "EnvironmentFile=-/etc/vole/runner.env" not in unit:
        bad |= fail("the unit does not read /etc/vole/runner.env",
                    "packaging/systemd/vole-runner.service")

    example = read("packaging/runner.env")
    if "VOLE_RUNNER_ARGS=--remote ssh://git@" not in example:
        bad |= fail("the shipped example has no working argument line", "packaging/runner.env")

    package = read("packaging/nfpm.yaml")
    for needed in ("packaging/systemd/vole-runner.service", "packaging/runner.env"):
        if needed not in package:
            bad |= fail(f"{needed} is not in the package", "packaging/nfpm.yaml")

    # What makes a fresh Debian or Ubuntu machine able to create a container at
    # all: no unit sandbox that defeats setuid newuidmap, a registry to resolve a
    # short image name against, and a cgroup manager that needs no user session.
    # Missing any of them reads on the instance as a repository whose build
    # failed, so each is checked by name and by the setting it exists for.
    if "NoNewPrivileges=false" not in unit:
        bad |= fail("the unit stops rootless runtimes from mapping the caller into a container",
                    "packaging/systemd/vole-runner.service")
    dropins = (
        ("packaging/containers/registries.conf",
         "/etc/containers/registries.conf.d/50-vole-runner.conf",
         "unqualified-search-registries"),
        ("packaging/containers/containers.conf",
         "/etc/containers/containers.conf.d/50-vole-runner.conf",
         "cgroup_manager"),
    )
    for src, dst, setting in dropins:
        if not os.path.exists(os.path.join(ROOT, src)):
            bad |= fail("missing", src)
            continue
        if setting not in read(src):
            bad |= fail(f"does not set {setting}", src)
        if f"src: {src}" not in package or f"dst: {dst}" not in package:
            bad |= fail(f"{src} is not installed as {dst}", "packaging/nfpm.yaml")
    return bad


def read(rel):
    with open(os.path.join(ROOT, rel), encoding="utf-8") as f:
        return f.read()


def check_sh(text, where):
    result = subprocess.run(["sh", "-n"], input=text, text=True, capture_output=True)
    if result.returncode != 0:
        return fail(result.stderr.strip(), where)
    return 0


def check_scripts():
    bad = 0
    for rel in ("cloud-init/render.sh",):
        path = os.path.join(DEPLOY, rel)
        if not os.path.exists(path):
            bad |= fail("missing", f"deploy/{rel}")
            continue
        if not os.access(path, os.X_OK):
            bad |= fail("is not executable", f"deploy/{rel}")
        with open(path, encoding="utf-8") as f:
            bad |= check_sh(f.read(), f"deploy/{rel}")
    return bad


def main():
    bad = 0
    bad |= check_yaml_files()

    lists = placeholder_lists()
    for template in TEMPLATES:
        if template not in lists:
            bad |= fail(f"render.sh does not render it", f"deploy/cloud-init/{template}")
            continue
        bad |= check_cloud_init(template, lists[template])

    if "vole.yaml" in lists:
        bad |= check_vole_template(lists["vole.yaml"])
    if "runner.yaml" in lists:
        bad |= check_runner_template(lists["runner.yaml"])

    bad |= check_scripts()
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
