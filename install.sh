#!/bin/sh
# Homelab Screen installer for Linux with systemd.
#
#   Install or upgrade:  curl -fsSL URL/install.sh | sudo sh
#   Uninstall:           curl -fsSL URL/install.sh | sudo sh -s -- uninstall
#   Uninstall and erase: curl -fsSL URL/install.sh | sudo sh -s -- uninstall --purge
#
# Options for install: --version vX.Y.Z   --no-start
# It is a function called on the last line, so a half-downloaded script does nothing.
set -eu

REPO="${HOMELAB_SCREEN_REPO:-ifeelsam/glance}"
BASE_URL="${HOMELAB_SCREEN_BASE_URL:-}" # for testing: a folder or server holding the release files
DESTDIR="${DESTDIR:-}"                  # for testing: install under this folder, touch no system state

NAME=homelab-screen
BIN="$DESTDIR/usr/local/bin/$NAME"
UNIT="$DESTDIR/etc/systemd/system/$NAME.service"
CONF_DIR="$DESTDIR/etc/$NAME"
SHARE_DIR="$DESTDIR/usr/local/share/$NAME"
STATE_DIR="$DESTDIR/var/lib/$NAME"

say() { printf '==> %s\n' "$*"; }
warn() { printf 'Warning: %s\n' "$*" >&2; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

usage() {
	cat <<USAGE
Homelab Screen installer

  install.sh [install] [--version vX.Y.Z] [--no-start]
  install.sh uninstall [--purge]

  --version   install a specific release instead of the latest
  --no-start  install but do not start the service
  --purge     uninstall: also delete the config and uptime history
USAGE
}

# Fetch a URL (or a local path, for testing) into a file.
fetch() {
	case "$1" in
	/*) cp "$1" "$2" ;;
	*)
		if have curl; then curl -fsSL --retry 3 -o "$2" "$1"
		elif have wget; then wget -q -O "$2" "$1"
		else die "curl or wget is needed to download files"
		fi
		;;
	esac
}

sha256_check() { # sha256_check CHECKSUM_FILE, run inside the download folder
	if have sha256sum; then sha256sum -c "$1" >/dev/null 2>&1
	elif have shasum; then shasum -a 256 -c "$1" >/dev/null 2>&1
	else die "sha256sum or shasum is needed to verify the download"
	fi
}

need_root() {
	[ -n "$DESTDIR" ] && return 0
	[ "$(id -u)" -eq 0 ] || die "this needs root. Run it with sudo, for example: curl -fsSL ... | sudo sh"
}

need_systemd() {
	[ -n "$DESTDIR" ] && return 0
	[ "$(uname -s)" = "Linux" ] || die "Homelab Screen runs on Linux servers. This is $(uname -s)."
	[ -d /run/systemd/system ] || die "systemd was not found. See 'Manual install' in the README to run it another way."
}

lan_ip() {
	ip=""
	if have hostname; then ip="$(hostname -I 2>/dev/null | awk '{print $1}')" || ip=""; fi
	if [ -z "$ip" ] && have ip; then
		ip="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i <= NF; i++) if ($i == "src") print $(i + 1)}')" || ip=""
	fi
	printf '%s' "${ip:-SERVER-IP}"
}

# The tag that "latest" points at right now, or nothing if it cannot be found.
latest_tag() {
	url=""
	if have curl; then
		url="$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null)" || url=""
	elif have wget; then
		url="$(wget -q -S --spider "https://github.com/$REPO/releases/latest" 2>&1 | awk '/^ *[Ll]ocation: /{u=$2} END{print u}')" || url=""
	fi
	case "$url" in
	*/releases/tag/v*) printf '%s' "${url##*/}" ;;
	esac
}

install_it() {
	version="latest"
	start=1
	while [ $# -gt 0 ]; do
		case "$1" in
		--version) [ $# -ge 2 ] || die "--version needs a value, such as v1.0.0"; version="$2"; shift ;;
		--no-start) start=0 ;;
		-h | --help) usage; exit 0 ;;
		*) die "unknown option: $1 (try --help)" ;;
		esac
		shift
	done
	need_root
	need_systemd

	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "unsupported CPU: $(uname -m). Builds exist for x86_64 and arm64." ;;
	esac

	# "latest" is looked up once and both files then come from that exact release.
	# Asking for each file from "latest" can return two different releases for a
	# few minutes after a new one is published, which fails the checksum.
	if [ -n "$BASE_URL" ]; then base="$BASE_URL"
	else
		if [ "$version" = "latest" ]; then
			tag="$(latest_tag)"
			[ -n "$tag" ] && version="$tag"
		fi
		if [ "$version" = "latest" ]; then base="https://github.com/$REPO/releases/latest/download"
		else base="https://github.com/$REPO/releases/download/$version"
		fi
	fi

	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT INT TERM
	file="${NAME}_linux_${arch}.tar.gz"

	say "Downloading Homelab Screen ($version, linux/$arch)"
	fetch "$base/$file" "$tmp/$file" || die "could not download $base/$file. Check the version, and that the release is public."
	fetch "$base/checksums.txt" "$tmp/checksums.txt" || die "could not download the checksum list"
	say "Verifying checksum"
	grep " $file\$" "$tmp/checksums.txt" >"$tmp/check.txt" || die "$file is not in checksums.txt"
	(cd "$tmp" && sha256_check check.txt) || die "checksum mismatch. The download is damaged, or GitHub is still switching to a new release. Try again in a few minutes, or install a specific version: sh -s -- --version vX.Y.Z"

	mkdir "$tmp/pkg"
	tar -xzf "$tmp/$file" -C "$tmp/pkg"
	[ -f "$tmp/pkg/$NAME" ] || die "the download does not contain $NAME"

	old=""
	[ -x "$BIN" ] && old="$("$BIN" -version 2>/dev/null | awk '{print $2}')" || true

	if [ -z "$DESTDIR" ]; then
		getent group "$NAME" >/dev/null 2>&1 || { say "Creating the $NAME group"; groupadd --system "$NAME"; }
		if ! getent passwd "$NAME" >/dev/null 2>&1; then
			say "Creating the $NAME user"
			shell=/bin/false
			for candidate in /usr/sbin/nologin /sbin/nologin /usr/bin/nologin; do [ -x "$candidate" ] && { shell="$candidate"; break; }; done
			useradd --system --gid "$NAME" --no-create-home --home-dir "/var/lib/$NAME" --shell "$shell" "$NAME"
		fi
		if [ -n "$old" ] && have systemctl && systemctl is-active --quiet "$NAME"; then systemctl stop "$NAME"; fi
	fi

	say "Installing files"
	mkdir -p "$(dirname "$BIN")" "$(dirname "$UNIT")" "$CONF_DIR" "$SHARE_DIR"
	install -m 755 "$tmp/pkg/$NAME" "$BIN"
	install -m 644 "$tmp/pkg/$NAME.service" "$UNIT"
	for extra in config.example.json docker-proxy.yml README.md SETUP.md LICENSE install.sh; do
		[ -f "$tmp/pkg/$extra" ] && install -m 644 "$tmp/pkg/$extra" "$SHARE_DIR/$extra"
	done

	# The config holds API keys, so only root and the service may read it.
	# An existing config is never touched.
	if [ -f "$CONF_DIR/config.json" ]; then
		say "Keeping your config at /etc/$NAME/config.json"
	else
		ip="$(lan_ip)"
		cat >"$CONF_DIR/config.json" <<CONFIG
{
  "title": "Homelab",
  "services": [
    { "name": "Homelab Screen", "group": "Start here", "local": "http://$ip:7070", "public": "" }
  ]
}
CONFIG
		say "Wrote a starter config at /etc/$NAME/config.json"
	fi
	if [ -z "$DESTDIR" ]; then
		chown root:"$NAME" "$CONF_DIR" "$CONF_DIR/config.json"
		chmod 750 "$CONF_DIR"
		chmod 640 "$CONF_DIR/config.json"
	fi

	if [ -z "$DESTDIR" ]; then
		systemctl daemon-reload
		if [ "$start" -eq 1 ]; then
			systemctl enable "$NAME" >/dev/null 2>&1
			systemctl reset-failed "$NAME" >/dev/null 2>&1 || true # a failed earlier try would block this one
			systemctl restart "$NAME"
			wait_until_up || {
				warn "the service did not answer on port 7070 within 15 seconds. Last log lines:"
				journalctl -u "$NAME" -n 15 --no-pager 2>/dev/null || true
				exit 1
			}
		else
			say "Not starting. Start it with: sudo systemctl enable --now $NAME"
		fi
	fi

	new="$("$BIN" -version 2>/dev/null | awk '{print $2}')" || new=""
	[ -n "$old" ] && [ "$old" != "$new" ] && say "Upgraded $old to $new" || say "Installed ${new:-Homelab Screen}"
	cat <<DONE

Open http://$(lan_ip):7070 in a browser on your network.

Next:
  1. Edit /etc/$NAME/config.json to add your services (see the README, "Configure").
  2. Reload the page, or run: sudo systemctl restart $NAME
  3. Check the service: systemctl status $NAME   Logs: journalctl -u $NAME -f

Do not expose port 7070 to the internet directly. For remote access use a tunnel
or VPN with its own login. To remove everything:
  sudo sh /usr/local/share/$NAME/install.sh uninstall --purge
DONE
}

wait_until_up() {
	i=0
	while [ "$i" -lt 15 ]; do
		if have curl && curl -fs -o /dev/null http://127.0.0.1:7070/; then return 0; fi
		if ! have curl && have wget && wget -q -O /dev/null http://127.0.0.1:7070/; then return 0; fi
		if ! have curl && ! have wget; then sleep 3; return 0; fi
		sleep 1
		i=$((i + 1))
	done
	return 1
}

uninstall_it() {
	purge=0
	while [ $# -gt 0 ]; do
		case "$1" in
		--purge) purge=1 ;;
		-h | --help) usage; exit 0 ;;
		*) die "unknown option: $1 (try --help)" ;;
		esac
		shift
	done
	need_root
	if [ -z "$DESTDIR" ] && have systemctl; then
		if systemctl list-unit-files "$NAME.service" 2>/dev/null | grep -q "$NAME"; then
			say "Stopping the service"
			systemctl disable --now "$NAME" >/dev/null 2>&1 || true
		fi
	fi
	say "Removing program files"
	rm -f "$BIN" "$UNIT"
	[ -z "$DESTDIR" ] && have systemctl && systemctl daemon-reload || true
	if [ "$purge" -eq 1 ]; then
		say "Erasing config and uptime history"
		rm -rf "$CONF_DIR" "$STATE_DIR" "$SHARE_DIR"
		if [ -z "$DESTDIR" ]; then
			have userdel && getent passwd "$NAME" >/dev/null 2>&1 && userdel "$NAME" || true
			have groupdel && getent group "$NAME" >/dev/null 2>&1 && groupdel "$NAME" || true
		fi
	else
		# The installer copy stays so you can still purge later.
		say "Kept your config (/etc/$NAME) and history (/var/lib/$NAME)"
		echo "   Erase them too with: sudo sh /usr/local/share/$NAME/install.sh uninstall --purge"
	fi
	cat <<DONE

Homelab Screen is removed.
If you started the Docker socket proxies from docker-proxy.yml, stop them with:
  docker compose -f docker-proxy.yml down
DONE
}

main() {
	case "${1:-install}" in
	install) [ $# -gt 0 ] && shift; install_it "$@" ;;
	uninstall) shift; uninstall_it "$@" ;;
	-h | --help | help) usage ;;
	--*) install_it "$@" ;;
	*) die "unknown command: $1 (try --help)" ;;
	esac
}

main "$@"
