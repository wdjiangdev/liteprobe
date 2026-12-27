#!/usr/bin/env bash
# 交叉编译 linux amd64/arm64 静态二进制到 dist/
set -euo pipefail
VERSION="${1:-$(git describe --tags --always 2>/dev/null || echo dev)}"
VERSION="${VERSION#v}"
mkdir -p dist
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "dist/liteprobe-linux-$arch" .
done
(cd dist && sha256sum liteprobe-linux-* > SHA256SUMS)
ls -la dist
