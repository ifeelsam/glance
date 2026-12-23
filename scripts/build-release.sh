#!/bin/sh
# Builds the release files in dist/: one tarball per CPU, checksums and the installer.
# Usage: scripts/build-release.sh v1.2.3
set -eu

version="${1:?usage: build-release.sh VERSION}"
root="$(cd "$(dirname "$0")/.." && pwd)"
dist="$root/dist"
rm -rf "$dist"
mkdir -p "$dist"

for arch in amd64 arm64; do
	stage="$dist/stage/$arch"
	mkdir -p "$stage"
	(cd "$root" && GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go build -trimpath \
		-ldflags "-s -w -X main.version=$version" -o "$stage/homelab-screen" .)
	for file in homelab-screen.service config.example.json docker-proxy.yml install.sh README.md SETUP.md LICENSE; do
		[ -f "$root/$file" ] && cp "$root/$file" "$stage/"
	done
	# Names carry no version, so ".../releases/latest/download/NAME" always works.
	tar -C "$stage" -czf "$dist/homelab-screen_linux_$arch.tar.gz" .
done
rm -rf "$dist/stage"
cp "$root/install.sh" "$dist/install.sh"

cd "$dist"
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum homelab-screen_linux_*.tar.gz >checksums.txt
else
	shasum -a 256 homelab-screen_linux_*.tar.gz >checksums.txt
fi
ls -l "$dist"
