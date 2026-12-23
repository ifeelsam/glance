#!/bin/sh
# Exercises install.sh against a locally built release, under a throwaway
# DESTDIR. It does not touch systemd, users or groups, so it runs anywhere.
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
pass=0
ok() { pass=$((pass + 1)); printf 'ok   %s\n' "$1"; }
bad() { printf 'FAIL %s\n' "$1" >&2; exit 1; }
expect() { eval "$2" >/dev/null 2>&1 && ok "$1" || bad "$1"; }
refuse() { eval "$2" >/dev/null 2>&1 && bad "$1" || ok "$1"; }

# Build for this machine's architecture only, to keep the test quick.
cd "$root"
case "$(uname -m)" in x86_64 | amd64) arch=amd64 ;; *) arch=arm64 ;; esac
mkdir -p "$work/release/stage"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -ldflags "-X main.version=v9.9.9" -o "$work/release/stage/homelab-screen" .
for f in homelab-screen.service config.example.json docker-proxy.yml install.sh README.md SETUP.md; do cp "$f" "$work/release/stage/"; done
tar -C "$work/release/stage" -czf "$work/release/homelab-screen_linux_$arch.tar.gz" .
(cd "$work/release" && { shasum -a 256 homelab-screen_linux_*.tar.gz 2>/dev/null || sha256sum homelab-screen_linux_*.tar.gz; } >checksums.txt)

export DESTDIR="$work/root" HOMELAB_SCREEN_BASE_URL="$work/release"
etc="$DESTDIR/etc/homelab-screen"

sh "$root/install.sh" >"$work/out.txt" 2>&1 || { cat "$work/out.txt"; bad "install exits cleanly"; }
ok "install exits cleanly"
expect "binary installed and executable" "[ -x $DESTDIR/usr/local/bin/homelab-screen ]"
expect "systemd unit installed" "grep -q ExecStart $DESTDIR/etc/systemd/system/homelab-screen.service"
# The service must run as a plain user. DynamicUser clashed with the shared group on real systems.
refuse "the unit does not use DynamicUser" "grep -q '^DynamicUser' $DESTDIR/etc/systemd/system/homelab-screen.service"
expect "the unit names its user and group" "grep -q '^User=homelab-screen' $DESTDIR/etc/systemd/system/homelab-screen.service && grep -q '^Group=homelab-screen' $DESTDIR/etc/systemd/system/homelab-screen.service"
expect "installer kept for uninstall" "[ -f $DESTDIR/usr/local/share/homelab-screen/install.sh ]"
expect "setup guide installed beside the readme" "[ -f $DESTDIR/usr/local/share/homelab-screen/SETUP.md ]"
expect "starter config is valid JSON with a service" "python3 -c 'import json,sys; assert json.load(open(sys.argv[1]))[\"services\"]' $etc/config.json"
expect "next steps are printed" "grep -q 'Edit /etc/homelab-screen/config.json' $work/out.txt"

echo '{"title":"Mine","services":[]}' >"$etc/config.json"
sh "$root/install.sh" >"$work/out2.txt" 2>&1
expect "upgrade keeps the edited config" "grep -q Mine $etc/config.json"
expect "upgrade says so" "grep -q 'Keeping your config' $work/out2.txt"

cp "$work/release/homelab-screen_linux_$arch.tar.gz" "$work/good.tgz"
printf 'tampered' >>"$work/release/homelab-screen_linux_$arch.tar.gz"
refuse "a damaged download is rejected" "sh $root/install.sh"
expect "and the reason is the checksum" "sh $root/install.sh 2>&1 | grep -qi checksum"
cp "$work/good.tgz" "$work/release/homelab-screen_linux_$arch.tar.gz"

refuse "unknown options are rejected" "sh $root/install.sh --nonsense"
refuse "unknown commands are rejected" "sh $root/install.sh frobnicate"
expect "help works" "sh $root/install.sh --help | grep -q uninstall"
expect "piping the script works" "cat $root/install.sh | sh -s -- --no-start"

rm -rf "$DESTDIR"
half=$(( $(wc -c <"$root/install.sh") / 2 ))
head -c "$half" "$root/install.sh" | sh >/dev/null 2>&1 || true
refuse "a truncated download installs nothing" "[ -e $DESTDIR/usr/local/bin/homelab-screen ]"

sh "$root/install.sh" >/dev/null 2>&1
sh "$root/install.sh" uninstall >"$work/out3.txt" 2>&1
refuse "uninstall removes the program" "[ -e $DESTDIR/usr/local/bin/homelab-screen ]"
refuse "uninstall removes the unit" "[ -e $DESTDIR/etc/systemd/system/homelab-screen.service ]"
expect "uninstall keeps the config" "[ -f $etc/config.json ]"
expect "uninstall says how to erase the rest" "grep -q -- '--purge' $work/out3.txt"
sh "$root/install.sh" uninstall --purge >/dev/null 2>&1
refuse "purge removes the config" "[ -e $etc ]"
expect "uninstalling twice is harmless" "sh $root/install.sh uninstall --purge"

printf '\n%s checks passed\n' "$pass"
