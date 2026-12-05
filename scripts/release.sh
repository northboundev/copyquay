#!/bin/sh
# Builds release binaries and SHA256SUMS into dist/.
# Usage: scripts/release.sh
set -eu
cd "$(dirname "$0")/.."

go vet ./...
go test ./...

rm -rf dist
mkdir dist
for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64; do
  os=${target%/*}
  arch=${target#*/}
  out="dist/copyquay-$os-$arch"
  [ "$os" = windows ] && out="$out.exe"
  echo "building $out"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$out" ./cmd/copyquay
done

cd dist
sha256sum copyquay-* > SHA256SUMS
cat SHA256SUMS
