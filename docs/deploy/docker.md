# Vole in a container

Vole is one process with its own SSH listener, so it fits in one container: no
`sshd`, no sidecar, and one volume holding the whole instance.

## What you need

- Docker with the Compose plugin.
- A clone of the Vole repository, because the image compiles from source.
- A DNS name, and something to terminate TLS. Vole can do TLS itself — see
  [Let Vole terminate TLS](#let-vole-terminate-tls) — but the default here is a
  proxy on the same host, which is how most container hosts are already set up.
- Your SSH public key.

## Build the image

From the repository root:

```sh
docker build -f deploy/docker/Dockerfile -t vole:local .
```

The first build compiles Vole and takes a few minutes; later ones reuse the
layers. Nothing about the running instance is in the image: state lives in a
volume, and the configuration is a file you mount.

## Configure and start

```sh
cd deploy/docker
cp vole.toml ./vole.toml
$EDITOR ./vole.toml          # set public_url to https://forge.example.com
docker compose up -d
```

`public_url` is the one setting that must be right before anyone signs in:
browsers bind a passkey to that address, and changing it later means re-enrolling
everyone.

The default ports are 2222 for Git over SSH and 8080 published on loopback, for a
proxy. Port 2222 is a plain TCP port, not HTTP: a proxy cannot route it, so
publish it directly.

Create the first account and make it an instance admin:

```sh
docker compose exec -T vole admin account create admin --key - < ~/.ssh/id_ed25519.pub
docker compose exec vole admin account role admin admin
```

Pushing works immediately, because the account and the key are written together.
The browser needs a passkey, which that command prints when the account has none:

```sh
docker compose exec vole admin account invite admin
```

Keep the link private: it is the one thing that grants browser access.

## Put TLS in front

The smallest thing that works is Caddy on the same host:

```caddyfile
forge.example.com {
	reverse_proxy 127.0.0.1:8080 {
		header_up Host {host}
	}
}
```

Caddy sets `X-Forwarded-For` itself, and `vole.toml` names that header, so the
per-client clone limit and the sign-in rate limits see the real address. Whatever
proxy you use has to keep the `Host` header unchanged: hosted sites are routed by
host name.

## Let Vole terminate TLS

If nothing else on the host serves 80 and 443, Vole can hold the certificate:

```toml
http_addr  = ":80"
https_addr = ":443"
public_url = "https://forge.example.com"
acme_email = "you@example.com"
```

and in `compose.yaml`, publish `80:80` and `443:443` instead of the loopback 8080.
The container runs as an unprivileged user, so add the capability for the two low
ports:

```yaml
    cap_add:
      - NET_BIND_SERVICE
```

The health check in the packaged `compose.yaml` asks `/healthz` on port 8080,
which is the proxy arrangement above. With `https_addr` set, port 80 answers the
certificate challenge and redirects everything else, so either point the check at
`https://127.0.0.1/healthz` or remove it.

## CI runners stay outside

A runner executes repository code in containers and needs a real OCI runtime, so
it does not belong in this container. Run it on the host or another machine and
point it at the instance:

```sh
vole runner --remote ssh://git@forge.example.com:2222 --container-runtime podman
```

See [CI runners](runner.md) for the machine setup, and [Runners](../runner.md) for
every option.

## Where the data is, and how to get it out

The volume holds everything: repositories, the account database, CI history,
logs, LFS objects, the SSH host key, and the key that seals repository secrets.

```sh
docker compose exec vole admin account backup /var/lib/vole/users.db.bak
docker compose cp vole:/var/lib/vole/users.db.bak ./users.db.bak
```

Two files must be copied out separately and kept apart from that backup: the SSH
host key, `data/ssh_host_ed25519_key`, and the secrets key, `data/secrets.key`. A
backup holding the data directory and that key is a backup of plaintext. The full
procedure is in [Operations § Back up an instance](../operations.md#back-up-an-instance).

A bind mount instead of a named volume works, but the directory has to be writable
by the image's user: `sudo chown -R 999:999 /srv/vole`.

## Upgrading

```sh
docker compose exec vole admin account backup /var/lib/vole/users.db.bak
docker compose cp vole:/var/lib/vole/users.db.bak ./users.db.bak
git pull
docker build -f deploy/docker/Dockerfile -t vole:local .
docker compose up -d
```

Back up first: the account database is migrated in place the first time a newer
binary reads it, and that migration cannot be undone. A new image also reads the
configuration file you mounted, so settings survive.
