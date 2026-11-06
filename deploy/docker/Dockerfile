# A Vole instance in one container: the server, its own SSH listener, and the
# Git it shells out to. Build it from the repository root, because the compiler
# needs the source:
#
#   docker build -f deploy/docker/Dockerfile -t vole .
#
# The base images are pinned the same way .vole/images pins them, so a rebuild
# compiles with the toolchain the release uses. The builder is the exact image
# the release workflow builds in; the runtime is the distribution the .deb and
# .rpm are made for.
#
# This image is the server only. A CI runner executes repository code in
# containers and needs a real OCI runtime on the host, so it belongs on the
# machine, not in here. See docs/runner.md.

FROM golang:1.27.3-bookworm@sha256:972b4110ba0f47539a975c31e52c64765e1ff19f2d74469ae4a595c6676e80a5 AS build

# The package links SQLite dynamically, so the binary is built against the
# system library rather than the driver's bundled copy; the runtime image
# installs the matching library below.
RUN apt-get update && apt-get install -y --no-install-recommends gcc libsqlite3-dev && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=1 go build -tags libsqlite3,sqlite_fts5 -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" -o /out/vole ./cmd/vole

FROM debian:13-slim@sha256:a72b4433de1cf7d6bae0c4cee74d0547f58601a643b3375f070c51600d63b6b2

# git is what the server runs for every push and clone; curl is the health
# check. Nothing else is needed: Vole is one process with no database server
# beside it.
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates curl git libsqlite3-0 \
    && rm -rf /var/lib/apt/lists/*

# The same layout the packages install: a service account that owns the instance
# and nothing else, and a state directory under it. Creating the data directory
# in the image is what lets a fresh named volume start out owned by that account.
RUN groupadd --system vole \
    && useradd --system --gid vole --home-dir /var/lib/vole --no-create-home \
        --shell /usr/sbin/nologin --comment "Vole software forge" vole \
    && install -d -o vole -g vole -m 0750 /var/lib/vole /var/lib/vole/data /etc/vole

COPY --from=build /out/vole /usr/bin/vole
COPY deploy/docker/vole.toml /etc/vole/vole.toml
COPY deploy/docker/entrypoint.sh /usr/local/bin/vole-entrypoint

# Every command in the container finds the instance without being told where it
# is: `docker run --rm <image> admin account list` works.
ENV VOLE_CONFIG=/etc/vole/vole.toml

USER vole

# 2222 is Git over SSH, the only write transport. 8080 is the web interface and
# anonymous clone; put a TLS proxy in front of it, or switch the configuration to
# https_addr and publish 80 and 443 instead.
EXPOSE 2222 8080

VOLUME ["/var/lib/vole"]

ENTRYPOINT ["/usr/local/bin/vole-entrypoint"]
CMD ["serve"]
