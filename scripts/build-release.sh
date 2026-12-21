#!/usr/bin/env bash
set -euo pipefail

version=${1:?Missing release version}
archive="dist/archives/igor-php_${version}_${GOOS}_${GOARCH}"
ldflags="-s -w -X main.Version=$version"
export CGO_ENABLED=1

case "$GOOS" in
  linux)
    export CC=musl-gcc
    ldflags+=" -extldflags=-static"
    ;;
  windows)
    export CC=x86_64-w64-mingw32-gcc
    ldflags+=" -extldflags=-static"
    ;;
esac

mkdir -p dist/archives
binary="igor-php$(go env GOEXE)"
go build -trimpath -ldflags "$ldflags" -o "dist/$binary" ./cmd/igor

if [[ $GOOS == windows ]]; then
  zip -qj "$archive.zip" LICENSE README.md "dist/$binary"
else
  tar -czf "$archive.tar.gz" LICENSE README.md -C dist "$binary"
fi
