#!/bin/sh
# Builds release binaries, THIRD_PARTY_NOTICES and SHA256SUMS into dist/.
# Usage: scripts/release.sh   (run from a clean tree, ideally on a tagged commit)
set -eu
cd "$(dirname "$0")/.."

if [ -n "$(git status --porcelain)" ]; then
  echo "The working tree has uncommitted changes. Commit or stash them first." >&2
  exit 1
fi

go vet ./...
go test ./...
go test -tags dev ./...
go test -tags ts_omit_logtail,ts_omit_peerapiserver ./...
go mod verify

rm -rf dist
mkdir dist
for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64; do
  os=${target%/*}
  arch=${target#*/}
  out="dist/copyquay-$os-$arch"
  [ "$os" = windows ] && out="$out.exe"
  echo "building $out"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -tags ts_omit_logtail,ts_omit_peerapiserver -ldflags "-s -w" -o "$out" ./cmd/copyquay
done

# Licence texts of every module compiled into any of the binaries.
notices=dist/THIRD_PARTY_NOTICES.txt
{
  echo "Copyquay release binaries include the following third-party modules."
  echo "The web app also embeds the Geist fonts, under the SIL Open Font License (web/fonts/LICENSE.txt)."
  for module in $(go version -m dist/copyquay-* | awk '$1 == "dep" { print $2 "@" $3 }' | sort -u); do
    dir=$(go mod download -json "$module" | sed -n 's/.*"Dir": "\(.*\)".*/\1/p')
    for licence in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE*; do
      [ -f "$licence" ] || continue
      printf '\n================================================================\n%s  (%s)\n================================================================\n\n' "$module" "$(basename "$licence")"
      cat "$licence"
    done
  done
  printf '\n================================================================\nweb/fonts/LICENSE.txt\n================================================================\n\n'
  cat web/fonts/LICENSE.txt
} > "$notices"

cd dist
sha256sum copyquay-* THIRD_PARTY_NOTICES.txt > SHA256SUMS
cat SHA256SUMS
