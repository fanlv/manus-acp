#!/bin/sh
# Run from the repository root with a stable vX.Y.Z tag.
set -eu
tag=${1:?usage: sh scripts/build-release.sh vX.Y.Z}
printf '%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || exit 1
version=${tag#v}
mkdir -p dist
for os in darwin linux windows; do
    ext=
    if [ "$os" = windows ]; then ext=.exe; fi
    for arch in arm64 amd64; do
        CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false \
            -ldflags "-s -w -X github.com/fanlv/manus-acp.Version=$version" \
            -o "dist/manus-acp-$os-$arch$ext" ./cmd/manus-acp
    done
done
cp scripts/install.sh scripts/install.ps1 dist/
printf '%s\n' "$version" > dist/VERSION
cd dist
set -- manus-acp-darwin-* manus-acp-linux-* manus-acp-windows-*.exe install.sh install.ps1 VERSION
if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@" > sha256sums.txt
else
    shasum -a 256 "$@" > sha256sums.txt
fi
