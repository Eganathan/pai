#!/bin/bash
# Builds the release archives into dist/. VERSION sets the reported version.
set -euo pipefail
cd "$(dirname "$0")/.."
rm -rf dist && mkdir dist
# A Mac's own tar adds Apple metadata that Linux tar warns about.
extra=()
if tar --version | grep -q bsdtar; then extra=(--no-xattrs --no-mac-metadata); fi
for os in darwin linux; do
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION:-dev}" -o dist/pai .
    COPYFILE_DISABLE=1 tar ${extra[@]+"${extra[@]}"} -czf "dist/pai-$os-$arch.tar.gz" -C dist pai
    rm dist/pai
  done
done
(cd dist && shasum -a 256 *.tar.gz > checksums.txt)
