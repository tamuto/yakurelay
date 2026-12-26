#!/usr/bin/env bash
# Build local release assets only. No tags, uploads, or GitHub credentials.
set -euo pipefail

if [[ $# != 1 || ! ${1:-} =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$ ]]; then
    echo "Usage: $0 v0.2.0" >&2
    exit 1
fi

cd "$(dirname "$0")/.."
tag=$1
version=${tag#v}
dest="$PWD/dist/$tag"

if ! command -v go >/dev/null && [[ -x /usr/local/go/bin/go ]]; then
    export PATH="/usr/local/go/bin:$PATH"
fi
for tool in go tar zip; do
    command -v "$tool" >/dev/null || { echo "Missing command: $tool" >&2; exit 1; }
done
if command -v sha256sum >/dev/null; then
    checksum=(sha256sum)
elif command -v shasum >/dev/null; then
    checksum=(shasum -a 256)
else
    echo "Install sha256sum or shasum." >&2
    exit 1
fi

if git rev-parse --verify HEAD 2>/dev/null; then
    if [[ -n $(git status --porcelain) ]]; then
        echo "Warning: local changes are included. Check the release target before uploading." >&2
    fi
fi

go test ./...
go vet ./...

mkdir -p dist
work=$(mktemp -d "$PWD/dist/.build.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/assets"
cp LICENSE README.md "$work/"
for os in linux darwin windows; do
    for arch in amd64 arm64; do
        echo "Building $os/$arch"
        name="yakurelay_${version}_${os}_${arch}"
        bin=yakurelay
        if [[ $os == windows ]]; then bin=yakurelay.exe; fi
        CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w -X main.version=$tag" \
            -o "$work/$bin" ./cmd/yakurelay
        if [[ $os == windows ]]; then
            (cd "$work" && zip -q "assets/$name.zip" "$bin" LICENSE README.md)
        else
            tar -czf "$work/assets/$name.tar.gz" -C "$work" "$bin" LICENSE README.md
        fi
    done
done

(
    cd "$work/assets"
    "${checksum[@]}" *.tar.gz *.zip > checksums.txt
    "${checksum[@]}" -c checksums.txt
)
mkdir -p "$dest"
mv "$work/assets/"* "$dest/"
echo "Upload the six archives and checksums.txt from $dest"
