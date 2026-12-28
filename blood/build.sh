#!/bin/sh
set -eu
cd "$(dirname "$0")"
blood build --release -o kool
here=$PWD
stage=$(mktemp -d "$here/.assets.XXXXXX")
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/bundle"
cp -R help completion prompts ../presets ../templates ../recipes "$stage/bundle/"
if test -e .assets; then
    test -f .assets/help/root && test -f .assets/prompts/all || {
        echo "Refusing to replace an unrelated .assets directory" >&2
        exit 1
    }
    mv .assets "$stage/old"
fi
if ! mv "$stage/bundle" .assets; then
    if test -d "$stage/old"; then mv "$stage/old" .assets; fi
    exit 1
fi
if test "${1-}" = --package; then
    case "$(uname -sm)" in
        "Linux x86_64") arch=amd64 ;;
        "Linux aarch64") arch=arm64 ;;
        *) echo "Unsupported release architecture" >&2; exit 1 ;;
    esac
    tar -czf "kool-blood-linux-$arch.tar.gz" kool .assets
fi
