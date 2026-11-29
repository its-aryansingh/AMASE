#!/bin/sh
set -eu

if [ "$#" -gt 1 ]; then
    printf 'Usage: %s [version]\n' "$0" >&2
    exit 2
fi
version=${1-0.0.0-dry-run}
case "$version" in
    ''|*[!ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._+-]*)
        printf 'Version must contain only ASCII letters, digits, dots, underscores, pluses, or hyphens.\n' >&2
        exit 2
        ;;
esac

module_dir=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
GOOS=$(go env GOHOSTOS)
GOARCH=$(go env GOHOSTARCH)
CGO_ENABLED=0
export GOOS GOARCH CGO_ENABLED

binary=amase
if [ "$GOOS" = windows ]; then binary=amase.exe; fi

temp_root=$(mktemp -d "${TMPDIR:-/tmp}/amase-repro.XXXXXXXXXX")
trap 'rm -rf -- "$temp_root"' 0
trap 'exit 1' HUP INT TERM

build_hash() {
    build_dir=$1
    mkdir "$build_dir"
    GOCACHE="$build_dir/cache" go -C "$module_dir" build -trimpath -buildvcs=false \
        "-ldflags=-s -w -buildid= -X main.version=$version" \
        -o "$build_dir/$binary" ./cmd/amase
    if command -v sha256sum >/dev/null 2>&1; then
        hash_line=$(sha256sum < "$build_dir/$binary")
    else
        hash_line=$(shasum -a 256 < "$build_dir/$binary")
    fi
    printf '%s\n' "${hash_line%% *}"
}

first_hash=$(build_hash "$temp_root/first")
printf 'Build 1 SHA-256: %s\n' "$first_hash"
second_hash=$(build_hash "$temp_root/second")
printf 'Build 2 SHA-256: %s\n' "$second_hash"
if [ "$first_hash" != "$second_hash" ]; then
    printf 'The release builds produced different hashes.\n' >&2
    exit 1
fi
