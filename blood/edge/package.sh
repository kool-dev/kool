#!/bin/sh
set -eu
out=$1
stage=$(mktemp -d "$out/edge.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/root/lib"
blood pkg fetch
blood build --release -o "$stage/root/edge"
ldd "$stage/root/edge" > "$stage/dependencies"
awk '$2 == "=>" && $3 ~ /^\// {print $3} $1 ~ /^\// {print $1}' "$stage/dependencies" |
while read -r lib; do
    cp -L "$lib" "$stage/root/lib/"
done
ln -s lib "$stage/root/lib64"
tar -C "$stage/root" --sort=name --mtime=@0 --owner=0 --group=0 -czf "$out/edge.tar.gz" .
