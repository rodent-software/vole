#!/usr/bin/env python3
"""Fail when a file under deploy/ would break someone's first deployment.

The deployment files are the ones nobody runs before a user does: a cloud-init
template with a stray placeholder, a boot script with a shell syntax error, or a
Dockerfile COPY whose source is missing fails on somebody's first boot, minutes
after they spent money on a machine.

What is checked:

- every YAML file under deploy/ parses;
- each cloud-init template renders with the placeholder list that
  deploy/cloud-init/render.sh uses for it, and no placeholder is left behind;
- the rendered user data is a cloud-config document with the files it promises,
  and its boot script is valid `sh`;
- the container Dockerfile copies files that exist in the build context, and its
  entrypoint is executable and valid `sh`;
- the packaged runner unit, its argument file, and the template that configures
  them agree on the names, because three files agreeing by memory is how a
  runner ends up enabled but idle.

It needs python3 and PyYAML, and nothing else: no container runtime, no cloud
credentials, and no network.
"""

import os
import re
import shlex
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
    "paca_package_url": "https://rodent.software/paca/releases/v0.2.0/artifacts/paca_0.2.0-1_amd64.deb",
    "paca_assets_url": "https://example.invalid/paca-linux-assets-amd64.tar.gz",
    "runner_network": "bridge",
    "runner_dir": "/var/lib/vole-runner",
    "runner_jobs": "--jobs 2",
    "runner_memory": "4G",
    "runner_cpus": "2",
    "runner_disk_reserve": "2G",
    "runner_labels": "--label gpu --label fast",
    "runner_guests": "--guest linux/amd64",
    # The SSH port the templates render. 2222 is the built-in listener; 22 is the
    # sshd front door, and then the derived values are empty so nothing names a
    # port. check_front_door_flavour renders both.
    "ssh_port": "2222",
    "ssh_listen": "tcp",
    "ssh_public_host_key_file": "",
    "ssh_front_door": "false",
    "ssh_url_port": ":2222",
    "ssh_scan_args": "-p 2222",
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


def render(template, names, overrides=None):
    values = dict(SAMPLE)
    values.update(overrides or {})
    missing = [n for n in names if n not in values]
    if missing:
        raise SystemExit(f"render.sh names placeholders with no sample value: {missing}")
    path = os.path.join(DEPLOY, "cloud-init", template)
    with open(path, encoding="utf-8") as f:
        text = f.read()
    for name in names:
        text = text.replace("${" + name + "}", values[name])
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
    goes for the Paca install, the guest assets, and the kvm group: a machine that
    loses any of them takes a job and fails it before a step runs.
    """
    bad = 0
    where = "deploy/cloud-init/runner.yaml"
    doc = yaml.safe_load(render("runner.yaml", names))
    files = {f.get("path"): f for f in doc.get("write_files") or []}

    env = files.get("/opt/vole-runner/runner.env", {}).get("content", "")
    args = [line for line in env.splitlines() if line.startswith("VOLE_RUNNER_ARGS=")]
    if len(args) != 1:
        return fail("runner.env must set VOLE_RUNNER_ARGS exactly once", where)
    if f"--remote ssh://git@{SAMPLE['forge_host']}{SAMPLE['ssh_url_port']}" not in args[0]:
        bad |= fail("VOLE_RUNNER_ARGS does not point at the instance", where)
    if SAMPLE["runner_guests"] not in args[0]:
        bad |= fail("VOLE_RUNNER_ARGS does not carry the advertised guest set", where)
    if SAMPLE["runner_labels"] not in args[0]:
        bad |= fail("VOLE_RUNNER_ARGS does not carry the labels", where)
    if SAMPLE["runner_jobs"] not in args[0]:
        bad |= fail("VOLE_RUNNER_ARGS does not carry the job count", where)
    # A runner built from this file must come up with finite limits. The VM
    # limits are the operator's settings, and a machine with none is one job away
    # from being out of service for every repository it serves (#211).
    for flag, value in (("--network", "bridge"), ("--memory", "4G"),
                        ("--cpus", "2"), ("--disk-reserve", "2G")):
        if f"{flag} {value}" not in args[0]:
            bad |= fail(f"VOLE_RUNNER_ARGS does not set {flag}", where)
    if "PACA_VIRTIOFSD=" not in env:
        bad |= fail("runner.env does not set PACA_VIRTIOFSD", where)

    script = files.get("/usr/local/sbin/vole-runner-first-boot", {}).get("content", "")
    for needed in ("install -m 0640 /opt/vole-runner/runner.env /etc/vole/runner.env",
                   "systemctl enable vole-runner",
                   "/etc/vole/runner_known_hosts",
                   "command -v paca",
                   "PACA_ASSETS_URL",
                   "usermod -aG kvm"):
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

    # A Paca runner needs a hypervisor and a KVM device, not a container-runtime
    # sandbox. The unit must stay reasonably hard while allowing both.
    if "NoNewPrivileges=false" in unit:
        bad |= fail("the unit disables no-new-privileges for a runtime it no longer uses",
                    "packaging/systemd/vole-runner.service")
    if "SupplementaryGroups=kvm" not in unit:
        bad |= fail("the unit does not give the runner the kvm group",
                    "packaging/systemd/vole-runner.service")
    return bad



def read(rel):
    with open(os.path.join(ROOT, rel), encoding="utf-8") as f:
        return f.read()


def check_sh(text, where):
    result = subprocess.run(["sh", "-n"], input=text, text=True, capture_output=True)
    if result.returncode != 0:
        return fail(result.stderr.strip(), where)
    return 0


def check_front_door_flavour(lists):
    """SSH_PORT=22 is the sshd front door: nothing rendered may name a port.

    A leftover :2222 is the failure this check exists for. It is not a typo a
    reader catches: a runner pinning a port nobody listens on fails its first
    lease, and a clone URL with the wrong port fails at the first push.
    """
    bad = 0
    overrides = {
        "ssh_port": "22",
        "ssh_listen": "socket",
        "ssh_public_host_key_file": "/etc/ssh/ssh_host_ed25519_key.pub",
        "ssh_front_door": "true",
        "ssh_url_port": "",
        "ssh_scan_args": "",
    }
    where = "deploy/cloud-init (SSH_PORT=22)"
    for template, names in lists.items():
        rendered = render(template, names, overrides)
        if ":2222" in rendered or "2222" in rendered:
            bad |= fail(f"{template} still names 2222 with SSH_PORT=22", where)

    if "runner.yaml" in lists:
        runner = render("runner.yaml", lists["runner.yaml"], overrides)
        if f"--remote ssh://git@{SAMPLE['forge_host']} " not in runner:
            bad |= fail("the runner's remote keeps a port with SSH_PORT=22", where)
        if 'ssh-keyscan -T 5 "$FORGE_HOST"' not in runner.replace("  ", " "):
            bad |= fail("the runner still scans a port with SSH_PORT=22", where)

    if "vole.yaml" in lists:
        vole = render("vole.yaml", lists["vole.yaml"], overrides)
        if 'ssh_addr = "0.0.0.0:22"' not in vole:
            bad |= fail("the forge does not name sshd's port with SSH_PORT=22", where)
        # The port alone is not the front door: without these two, Vole would try
        # to bind 22 itself and lose to sshd on first boot.
        for needed in ('ssh_listen = "socket"',
                       'ssh_public_host_key_file = "/etc/ssh/ssh_host_ed25519_key.pub"',
                       "SSH_FRONT_DOOR='true'",
                       "Include /usr/share/vole/sshd/vole.conf"):
            if needed not in vole:
                bad |= fail(f"SSH_PORT=22 renders no {needed!r}", where)
        if f"ssh://git@{SAMPLE['hostname']}/" not in vole:
            bad |= fail("the clone URL still carries a port with SSH_PORT=22", where)

        # And the other direction: the default render must not touch sshd.
        direct = render("vole.yaml", lists["vole.yaml"])
        if "Include /usr/share/vole/sshd/vole.conf" not in direct:
            bad |= fail("the default render does not mention the drop-in at all",
                        "deploy/cloud-init/vole.yaml")
        if "SSH_FRONT_DOOR='false'" not in direct:
            bad |= fail("the default render does not guard the sshd change", "deploy/cloud-init/vole.yaml")
    return bad


def check_package_config():
    """The unprivileged postinstall and service must be able to read the config."""
    where = "packaging/nfpm.yaml"
    entry = re.search(
        r"(?ms)^  - src: packaging/vole\.toml\n(.*?)(?=^  - |\Z)",
        read(where),
    )
    if not entry or "mode: 0644" not in entry.group(1):
        return fail("/etc/vole/vole.toml must have file_info mode 0644", where)
    if 'ssh_listen = "auto"' not in read("packaging/vole.toml"):
        return fail("the packaged config does not default to ssh_listen = \"auto\"",
                    "packaging/vole.toml")
    return 0


def check_front_door_package():
    """The package and the automatic front-door helper agree on every path.

    Three files have to agree across a package boundary: the account postinstall
    creates, the shell it is given, and the Match block the drop-in carries. The
    root setup unit resolves ssh_listen = "auto" before vole.service, so the
    package still does not write /etc/ssh itself.
    """
    bad = 0
    where = "packaging/nfpm.yaml"
    package = read("packaging/nfpm.yaml")
    for src, dst in (
        ("packaging/sshd/vole-linux.conf", "/usr/share/vole/sshd/vole.conf"),
        ("packaging/sshd/ssh-shell", "/usr/lib/vole/ssh-shell"),
        ("packaging/systemd/vole.tmpfiles", "/usr/lib/tmpfiles.d/vole.conf"),
        ("packaging/systemd/vole-ssh-setup.service", "/usr/lib/systemd/system/vole-ssh-setup.service"),
    ):
        if not os.path.exists(os.path.join(ROOT, src)):
            bad |= fail("missing", src)
            continue
        if f"src: {src}" not in package or f"dst: {dst}" not in package:
            bad |= fail(f"{src} is not shipped as {dst}", where)
    if "dst: /etc/ssh" in package:
        bad |= fail("the package writes into /etc/ssh; enabling sshd is the operator's decision", where)

    post = read("packaging/scripts/postinstall.sh")
    for needed in ("/usr/lib/vole/ssh-shell", 'install -d -o vole -g "$SSH_ACCOUNT" -m 2770 /run/vole',
                   "usermod -aG"):
        if needed not in post:
            bad |= fail(f"the postinstall never mentions {needed!r}", "packaging/scripts/postinstall.sh")
    # One account name, four files: postinstall creates it, tmpfiles gives
    # /run/vole its group, the unit gets that group, and the drop-in matches it.
    # A name that drifts in one of them is a forge nobody can push to.
    account = re.search(r"^SSH_ACCOUNT=(\S+)$", post, re.MULTILINE)
    if not account:
        bad |= fail("the postinstall does not name the account it creates",
                    "packaging/scripts/postinstall.sh")
        return bad
    account = account.group(1)

    tmpfiles = read("packaging/systemd/vole.tmpfiles")
    if f"d /run/vole 2770 vole {account} -" not in tmpfiles:
        bad |= fail(f"does not create /run/vole with group {account}",
                    "packaging/systemd/vole.tmpfiles")

    unit = read("packaging/systemd/vole.service")
    for needed in (f"SupplementaryGroups={account}", "ReadWritePaths=/run/vole",
                   "Wants=network-online.target vole-ssh-setup.service",
                   "After=network-online.target vole-ssh-setup.service",
                   "CapabilityBoundingSet=CAP_NET_BIND_SERVICE"):
        if needed not in unit:
            bad |= fail(f"the unit does not set {needed}", "packaging/systemd/vole.service")

    setup = read("packaging/systemd/vole-ssh-setup.service")
    for needed in ("ExecStart=/usr/bin/vole ssh-setup --config /etc/vole/vole.toml",
                   "Before=vole.service"):
        if needed not in setup:
            bad |= fail(f"the SSH setup unit does not set {needed}",
                        "packaging/systemd/vole-ssh-setup.service")

    dropin = read("packaging/sshd/vole-linux.conf")
    if f"Match User {account}" not in dropin:
        bad |= fail(f"the drop-in does not match the account {account} the package creates",
                    "packaging/sshd/vole-linux.conf")
    if "AuthorizedKeysCommandUser vole" not in dropin:
        bad |= fail("the drop-in runs the auth command as the wrong account", "packaging/sshd/vole-linux.conf")
    return bad


def check_container():
    """The image definition copies files that are present in its context.

    The GitHub mirror builds the Dockerfile outside this repository's verify
    workflow, so a renamed COPY source would only surface as a failed image
    build there. Every COPY source is relative to the repository root, which is
    the build context. The base images are pinned by digest so the build cannot
    pick up a different compiler or runtime between runs.
    """
    bad = 0
    where = "deploy/docker/Dockerfile"
    dockerfile = read(where)
    for line in dockerfile.splitlines():
        match = re.match(r"\s*COPY\s+(.*)$", line)
        if not match:
            continue
        raw = shlex.split(match.group(1))
        if any(p.startswith("--from") for p in raw):
            continue
        parts = [p for p in raw if not p.startswith("--")]
        for source in parts[:-1]:
            if "*" in source:
                continue
            if not os.path.exists(os.path.join(ROOT, source)):
                bad |= fail(f"COPY {source} is not in the build context", where)
    if not os.path.exists(os.path.join(ROOT, ".dockerignore")):
        bad |= fail("missing .dockerignore at the repository root", where)
    if not os.path.exists(os.path.join(ROOT, "deploy/docker/vole.toml")):
        bad |= fail("missing deploy/docker/vole.toml", where)
    return bad


def check_scripts():
    """Every shell script that runs as root or as a login shell must parse.

    render.sh is run by whoever deploys, postinstall.sh by the package manager as
    root on every install and upgrade, ssh-shell by sshd as the account it is
    the shell of, and entrypoint.sh on every container start. A syntax error in
    any of them is discovered at the worst moment, so `sh -n` here costs nothing.
    """
    bad = 0
    for rel, executable in (
        ("deploy/cloud-init/render.sh", True),
        ("deploy/docker/entrypoint.sh", True),
        ("packaging/runner-install.sh", True),
        ("packaging/scripts/postinstall.sh", False),
        ("packaging/sshd/ssh-shell", True),
    ):
        path = os.path.join(ROOT, rel)
        if not os.path.exists(path):
            bad |= fail("missing", rel)
            continue
        if executable and not os.access(path, os.X_OK):
            bad |= fail("is not executable", rel)
        with open(path, encoding="utf-8") as f:
            bad |= check_sh(f.read(), rel)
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

    bad |= check_front_door_flavour(lists)
    bad |= check_package_config()
    bad |= check_front_door_package()
    bad |= check_container()
    bad |= check_scripts()
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
