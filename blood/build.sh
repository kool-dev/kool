#!/bin/sh
set -eu
cd "$(dirname "$0")"
blood build --release -o kool
here=$PWD
stage=$(mktemp -d "$here/.assets.XXXXXX")
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/bundle"
(cd edge && blood build --release -o "$stage/edge")
# Package only the listener and its runtime libraries for Docker import.
mkdir -p "$stage/root/lib"
cp "$stage/edge" "$stage/root/edge"
ldd "$stage/edge" | awk '$2 == "=>" && $3 ~ /^\// {print $3} $1 ~ /^\// {print $1}' |
while read -r lib; do
    cp -L "$lib" "$stage/root/lib/"
done
ln -s lib "$stage/root/lib64"
tar -C "$stage/root" --sort=name --mtime=@0 --owner=0 --group=0 -czf "$stage/bundle/edge.tar.gz" .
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
