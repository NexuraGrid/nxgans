# syntax=docker/dockerfile:1
#
# The nxgans installer site (https://nxgans.nexuragrid.com). It serves:
#   /download                      npm tarball: npm i -g https://nxgans.nexuragrid.com/download
#   /install.sh                    shell installer: curl -fsSL https://nxgans.nexuragrid.com/install.sh | sh
#   /bin/<os>-<arch>/nxgans[.exe]  the binaries, plus /bin/SHA256SUMS
#   /version                       the version every file above was built from
#
# The build context is the repository root (deploy/installer/compose.yml sets
# it). .git is part of it so Go stamps the tag and commit into the binaries,
# exactly as a local `go build` does; it stays in the build stage.

ARG GO_IMAGE=golang:1.27.2
ARG NODE_IMAGE=node:24-alpine
ARG NGINX_IMAGE=nginxinc/nginx-unprivileged:1.30-alpine

# ---- build: one static binary per platform ----
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0
RUN set -eu; \
    for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do \
      os=${target%/*}; arch=${target#*/}; ext=; \
      if [ "$os" = windows ]; then ext=.exe; fi; \
      GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" \
        -o "/out/bin/$os-$arch/nxgans$ext" ./cmd/nxgans; \
    done; \
    "/out/bin/linux-$(go env GOARCH)/nxgans" -V | awk '{print $2}' > /out/version; \
    cd /out/bin && sha256sum */nxgans* > SHA256SUMS

# ---- npm: the same binaries, packed with a launcher that picks the right one ----
FROM ${NODE_IMAGE} AS npm
WORKDIR /pkg
COPY deploy/installer/npm/ ./
COPY LICENSE NOTICE ./
COPY --from=build /out/bin/ ./binaries/
COPY --from=build /out/version /tmp/version
# npm needs semver: v1.2.3 -> 1.2.3, v1.2.3-dev -> 1.2.3-dev, dev -> 0.0.0-dev.
RUN set -eu; \
    v=$(sed 's/^v//' /tmp/version); \
    if [ "$v" = dev ] || [ -z "$v" ]; then v=0.0.0-dev; fi; \
    npm pkg set version="$v"; \
    rm binaries/SHA256SUMS; \
    npm pack --silent > /dev/null; \
    mv nxgans-*.tgz /nxgans.tgz

# ---- site: static files only, served by an unprivileged nginx ----
FROM ${NGINX_IMAGE}
COPY deploy/installer/nginx.conf /etc/nginx/conf.d/default.conf
COPY deploy/installer/install.sh /usr/share/nginx/html/install.sh
COPY --from=build /out/bin/ /usr/share/nginx/html/bin/
COPY --from=build /out/version /usr/share/nginx/html/version
COPY --from=npm /nxgans.tgz /usr/share/nginx/html/nxgans.tgz
EXPOSE 8080
