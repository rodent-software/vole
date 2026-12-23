# Deploy in Docker

The Vole server image runs `vole serve` on a Linux host. It carries Git and a
starting `vole.toml`, and its entrypoint prepares the instance on first start.
Images are published for `linux/amd64` and `linux/arm64`.

The image is the forge server only. It does not include Paca or a CI runner, and
it does not install the `vole` CLI on the host.

## Pull the image

Release images live on GitHub Container Registry:

```sh
docker pull ghcr.io/rodent-software/vole:v0.3.0
```

Release tags are published as both `vX.Y.Z` and `X.Y.Z`; `latest` and
`sha-<short>` follow `main`. Pin a release tag for a deployed instance.

## Run the server

Start Vole with a named volume for its data and publish its ports on loopback
for a local instance:

```sh
docker run -d --name vole \
  --restart unless-stopped \
  -p 127.0.0.1:2222:2222 \
  -p 127.0.0.1:8080:8080 \
  -v vole-data:/var/lib/vole \
  ghcr.io/rodent-software/vole:v0.3.0
```

- `127.0.0.1:2222` is Git over SSH, the write transport.
- `127.0.0.1:8080` is the web interface and anonymous HTTP clone.
- `/var/lib/vole` holds the data directory and the instance's SSH host key. Keep
  the volume; replacing the container with the same volume keeps the instance.

The entrypoint runs `vole admin init --config /etc/vole/vole.toml` each time the
container starts. It is idempotent, so later starts leave existing state alone.
Follow the logs with:

```sh
docker logs -f vole
```

The shipped configuration listens on `0.0.0.0:2222` and `0.0.0.0:8080` inside
the container and leaves `public_url` unset. Browser passkey sign-in therefore
stays disabled; use the CLI, or set `public_url` and HTTPS for a shared server.

## Create an account and repository

Run administration inside the server container. The image sets `VOLE_CONFIG` to
`/etc/vole/vole.toml`, so the commands below find the instance without extra
flags. Pipe your public key into the account command:

```sh
docker exec -i vole vole admin account create you --key - < ~/.ssh/id_ed25519.pub
docker exec vole vole admin repo create demo
docker exec vole vole admin acl set-role demo you admin
```

New repositories are private. Allow anonymous reads when you want to browse
`demo` without signing in:

```sh
docker exec vole vole admin acl set-default-role demo reader
```

Clone and push from the host as usual:

```sh
git clone ssh://git@127.0.0.1:2222/demo.git
cd demo
git branch -M main
printf '# demo\n' > README.md
git add README.md
git commit -m "Start the repository"
git push -u origin main
```

Open <http://127.0.0.1:8080/demo> to see the repository. To work with issues or
change requests from the clone, install the `vole` CLI on the host or run a
container with the clone mounted; the server image does not put the CLI on the
host.

## Configure the instance

The image's configuration is `/etc/vole/vole.toml`, with
`data_dir = "/var/lib/vole/data"`. Extract the shipped file to start a custom
configuration:

```sh
docker run --rm --entrypoint cat ghcr.io/rodent-software/vole:v0.3.0 \
  /etc/vole/vole.toml > vole.toml
```

Edit `vole.toml`, then mount it read-only and keep
`data_dir = "/var/lib/vole/data"` so the named volume still holds all instance
state:

```sh
docker run -d --name vole \
  --restart unless-stopped \
  -p 2222:2222 \
  -p 80:80 \
  -p 443:443 \
  -v "$PWD/vole.toml:/etc/vole/vole.toml:ro" \
  -v vole-data:/var/lib/vole \
  ghcr.io/rodent-software/vole:v0.3.0
```

Set `http_addr = ":80"`, `https_addr = ":443"`, `public_url`, and `acme_email`
in `vole.toml` to let Vole serve HTTPS on ports 80 and 443. If another proxy
terminates TLS, keep `https_addr` empty and point `public_url` at the proxy as
described in [Configuration](../configuration.md#running-behind-a-proxy).
Keep the published SSH port aligned with the clone URLs you hand out.

Back up the volume as you would a package install; see
[Backup and restore](../backup-and-restore.md).

## Run a CI runner separately

The server image does not execute workflows or include Paca. A runner needs Paca
and its guest assets on a host with KVM, or in Paca's Docker image. See
[Runner](../runner.md) and Paca's
[Running Paca in Docker](https://paca.rodent.software/docker/).
