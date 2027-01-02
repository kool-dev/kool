#!/bin/sh
set -eu
cd "$(dirname "$0")"
case "$(uname -sm)" in
    "Linux x86_64") platform=linux-amd64 ;;
    "Linux aarch64") platform=linux-arm64 ;;
    "Darwin arm64") platform=darwin-arm64 ;;
    MINGW*' x86_64'|MSYS*' x86_64') platform=windows-amd64 ;;
    *) echo "Unsupported platform: $(uname -sm)" >&2; exit 1 ;;
esac
exe=kool
if test "$platform" = windows-amd64; then exe=kool.exe; fi
blood pkg fetch
blood build --release -o "$exe"
here=$PWD
stage=$(mktemp -d "$here/.assets.XXXXXX")
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/bundle"
if test "${1-}" != --cli-only; then
    if test -n "${KOOL_EDGE_ARCHIVE:-}"; then
        cp "$KOOL_EDGE_ARCHIVE" "$stage/bundle/edge.tar.gz"
    elif test "${platform%-*}" = linux; then
        (cd edge && sh package.sh "$stage/bundle")
    else
        # Docker Desktop runs a Linux listener even for a native desktop CLI.
        (cd edge && docker buildx build --platform "linux/${platform#*-}" \
            --output "type=local,dest=../${stage##*/}/bundle" .)
    fi
    test -s "$stage/bundle/edge.tar.gz"
fi
cp -R help completion prompts guide ../presets ../templates ../recipes "$stage/bundle/"
cp ../skills/kool-mcp/SKILL.md "$stage/bundle/guide/skill"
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
    COPYFILE_DISABLE=1 tar -czf "kool-blood-$platform.tar.gz" "$exe" .assets
fi
