#!/bin/sh
# Avalok agent installer for Linux (systemd, amd64/arm64).
#
#   curl -fsSL {{SERVER_URL}}/agent/install.sh | sudo sh -s -- --token <TOKEN>
#
# Options:
#   --token TOKEN        enrollment token from Fleet > Agents (needed unless already enrolled)
#   --server URL         Avalok URL (default: {{SERVER_URL}})
#   --name NAME          agent name shown in Avalok (default: hostname)
#   --labels k=v,k2=v2   labels for the agent
#   --allow-files GLOBS  comma-separated file globs the agent may read (default /var/log/**)
#   --version X.Y.Z      agent version (default: {{VERSION}}, or the latest release)
#   --user USER          service user (default avalok-agent; "root" reads every file)
#   --uninstall          remove the service and binary (add --purge to delete config/state)
#
# Environment:
#   AVALOK_AGENT_DOWNLOAD_URL  base URL holding the release archive and checksums.txt
#                              (default https://github.com/avalokhq/avalok/releases/download/v<VERSION>)
#   HTTPS_PROXY / NO_PROXY     used for the download and saved for the service
#
# Re-running the script is safe: it upgrades the binary, updates the given settings in
# /etc/avalok-agent/agent.yaml (keeping your edits) and restarts the service.
set -eu

SERVER_URL="{{SERVER_URL}}"
VERSION="{{VERSION}}"
TOKEN=""
NAME=""
LABELS=""
ALLOW_FILES=""
SVC_USER=""
UNINSTALL=0
PURGE=0

BIN_DIR=/usr/local/bin
BIN="$BIN_DIR/avalok-agent"
CONF_DIR=/etc/avalok-agent
CONF="$CONF_DIR/agent.yaml"
ENV_FILE="$CONF_DIR/agent.env"
REPO_URL=https://github.com/avalokhq/avalok

say() { printf 'avalok: %s\n' "$*"; }
warn() { printf 'avalok: warning: %s\n' "$*" >&2; }
die() {
	printf 'avalok: error: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat <<EOF
Usage: install.sh [options]

  --token TOKEN        enrollment token from Fleet > Agents
  --server URL         Avalok URL (default: ${SERVER_URL:-none})
  --name NAME          agent name (default: hostname)
  --labels k=v,k2=v2   agent labels
  --allow-files GLOBS  comma-separated file globs the agent may read (default /var/log/**)
  --version X.Y.Z      agent version (default: latest)
  --user USER          service user (default avalok-agent; root reads every file)
  --uninstall [--purge]  remove the agent (--purge also deletes config and identity)
EOF
	exit "${1:-0}"
}

need_value() {
	[ "$2" -ge 2 ] || die "$1 needs a value"
}

while [ $# -gt 0 ]; do
	case "$1" in
	--token) need_value "$1" $#; TOKEN=$2; shift 2 ;;
	--token=*) TOKEN=${1#*=}; shift ;;
	--server) need_value "$1" $#; SERVER_URL=$2; shift 2 ;;
	--server=*) SERVER_URL=${1#*=}; shift ;;
	--name) need_value "$1" $#; NAME=$2; shift 2 ;;
	--name=*) NAME=${1#*=}; shift ;;
	--labels) need_value "$1" $#; LABELS=$2; shift 2 ;;
	--labels=*) LABELS=${1#*=}; shift ;;
	--allow-files) need_value "$1" $#; ALLOW_FILES=$2; shift 2 ;;
	--allow-files=*) ALLOW_FILES=${1#*=}; shift ;;
	--version) need_value "$1" $#; VERSION=$2; shift 2 ;;
	--version=*) VERSION=${1#*=}; shift ;;
	--user) need_value "$1" $#; SVC_USER=$2; shift 2 ;;
	--user=*) SVC_USER=${1#*=}; shift ;;
	--uninstall) UNINSTALL=1; shift ;;
	--purge) PURGE=1; shift ;;
	-h | --help) usage 0 ;;
	*) die "unknown option: $1 (see --help)" ;;
	esac
done

# Placeholders that were not filled in by the server count as unset.
case "$SERVER_URL" in *'{{'*) SERVER_URL="" ;; esac
case "$VERSION" in *'{{'* | dev) VERSION="" ;; esac
VERSION=${VERSION#v}

[ "$(id -u)" -eq 0 ] || die "this installer must run as root: curl -fsSL ... | sudo sh -s -- --token <TOKEN>"
[ "$(uname -s)" = "Linux" ] || die "this installer supports Linux only (use install.ps1 on Windows)"

# ---- uninstall ----
if [ "$UNINSTALL" -eq 1 ]; then
	if [ -x "$BIN" ]; then
		if [ "$PURGE" -eq 1 ]; then
			"$BIN" uninstall --config "$CONF" --purge || warn "service removal reported an error"
		else
			"$BIN" uninstall --config "$CONF" || warn "service removal reported an error"
		fi
	else
		warn "$BIN not found; removing leftovers only"
		if command -v systemctl >/dev/null 2>&1; then
			systemctl disable --now avalok-agent >/dev/null 2>&1 || true
			rm -f /etc/systemd/system/avalok-agent.service
			systemctl daemon-reload || true
		fi
	fi
	rm -f "$BIN"
	if [ "$PURGE" -eq 1 ]; then
		rm -rf "$CONF_DIR" /var/lib/avalok-agent
		if id avalok-agent >/dev/null 2>&1; then
			userdel avalok-agent >/dev/null 2>&1 || warn "could not delete the avalok-agent user"
		fi
		say "avalok-agent removed, including its configuration and identity"
	else
		say "avalok-agent removed (configuration kept in $CONF_DIR; use --purge to delete it)"
	fi
	exit 0
fi

# ---- prerequisites ----
if ! command -v systemctl >/dev/null 2>&1 || [ ! -d /run/systemd/system ]; then
	die "systemd is not running on this host. Download the binary from $REPO_URL/releases and start it with your init system: avalok-agent run --config $CONF"
fi

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --retry 3 --connect-timeout 15 -o "$2" "$1"; }
	resolve_latest() { curl -fsSLI --connect-timeout 15 -o /dev/null -w '%{url_effective}' "$REPO_URL/releases/latest"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -T 30 -O "$2" "$1"; }
	resolve_latest() { wget -q -S --spider -T 30 "$REPO_URL/releases/latest" 2>&1 | sed -n 's/^ *[Ll]ocation: *//p' | tail -n 1; }
else
	die "curl (or wget) is required: install it with your package manager (apt install curl / dnf install curl)"
fi

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
	die "sha256sum is required to verify the download (install coreutils)"
fi

command -v tar >/dev/null 2>&1 || die "tar is required"

proxy_hint() {
	if [ -z "${HTTPS_PROXY:-}${https_proxy:-}" ]; then
		echo "If this host reaches the internet through a proxy, export HTTPS_PROXY=http://proxy:3128 and run the installer with 'sudo -E'."
	else
		echo "The download used the proxy ${HTTPS_PROXY:-${https_proxy:-}}; check that it allows github.com."
	fi
}

case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) die "unsupported CPU architecture $(uname -m) (supported: amd64, arm64)" ;;
esac

if [ -z "$VERSION" ]; then
	latest=$(resolve_latest || true)
	VERSION=${latest##*/}
	VERSION=${VERSION#v}
	case "$VERSION" in
	'' | latest | releases) die "could not find the latest release on $REPO_URL. $(proxy_hint) Or pass --version X.Y.Z." ;;
	esac
fi

# ---- download and verify ----
ASSET="avalok-agent_${VERSION}_linux_${ARCH}.tar.gz"
BASE_URL=${AVALOK_AGENT_DOWNLOAD_URL:-$REPO_URL/releases/download/v$VERSION}
BASE_URL=${BASE_URL%/}

TMP=$(mktemp -d 2>/dev/null || mktemp -d -t avalok-agent)
trap 'rm -rf "$TMP"' EXIT INT TERM

say "downloading avalok-agent $VERSION ($ARCH)"
fetch "$BASE_URL/$ASSET" "$TMP/$ASSET" || die "could not download $BASE_URL/$ASSET. $(proxy_hint)"
fetch "$BASE_URL/checksums.txt" "$TMP/checksums.txt" || die "could not download $BASE_URL/checksums.txt. $(proxy_hint)"

want=$(awk -v f="$ASSET" '$2 == f || $2 == "*" f { print $1; exit }' "$TMP/checksums.txt")
[ -n "$want" ] || die "$ASSET is not listed in checksums.txt"
got=$(sha256 "$TMP/$ASSET")
[ "$want" = "$got" ] || die "checksum mismatch for $ASSET (expected $want, got $got): the download is corrupt or was tampered with"

tar -xzf "$TMP/$ASSET" -C "$TMP" || die "could not unpack $ASSET"
src="$TMP/avalok-agent"
[ -f "$src" ] || src=$(find "$TMP" -type f -name avalok-agent | head -n 1)
if [ -z "$src" ] || [ ! -f "$src" ]; then
	die "avalok-agent binary not found in $ASSET"
fi

mkdir -p "$BIN_DIR"
# Install next to the target and rename so a running agent keeps its old binary until restart.
cp "$src" "$BIN.new"
chmod 0755 "$BIN.new"
mv -f "$BIN.new" "$BIN"
say "installed $BIN ($("$BIN" version 2>/dev/null | head -n 1 || echo "$VERSION"))"

# ---- service user ----
if [ -z "$SVC_USER" ]; then
	SVC_USER=avalok-agent
fi
if [ "$SVC_USER" = "avalok-agent" ] && ! id avalok-agent >/dev/null 2>&1; then
	nologin=/usr/sbin/nologin
	[ -x "$nologin" ] || nologin=/sbin/nologin
	[ -x "$nologin" ] || nologin=/bin/false
	if command -v useradd >/dev/null 2>&1; then
		useradd --system --no-create-home --home-dir /var/lib/avalok-agent --shell "$nologin" \
			--comment "Avalok agent" avalok-agent || die "could not create the avalok-agent user"
	elif command -v adduser >/dev/null 2>&1; then
		adduser -S -H -h /var/lib/avalok-agent -s "$nologin" avalok-agent || die "could not create the avalok-agent user"
	else
		die "cannot create the avalok-agent user (no useradd/adduser); create it or pass --user root"
	fi
	say "created system user avalok-agent"
fi

# ---- proxy for the service ----
mkdir -p "$CONF_DIR"
if [ -n "${HTTPS_PROXY:-}${https_proxy:-}" ]; then
	umask 077
	{
		echo "# Written by the Avalok installer. Proxy settings for avalok-agent."
		echo "HTTPS_PROXY=${HTTPS_PROXY:-${https_proxy:-}}"
		if [ -n "${NO_PROXY:-}${no_proxy:-}" ]; then
			echo "NO_PROXY=${NO_PROXY:-${no_proxy:-}}"
		fi
	} >"$ENV_FILE"
	umask 022
	say "saved proxy settings to $ENV_FILE"
fi

# ---- config, service, enrollment ----
set -- --config "$CONF" --user "$SVC_USER" --no-start
[ -n "$SERVER_URL" ] && set -- "$@" --server "$SERVER_URL"
[ -n "$NAME" ] && set -- "$@" --name "$NAME"
[ -n "$LABELS" ] && set -- "$@" --labels "$LABELS"
[ -n "$ALLOW_FILES" ] && set -- "$@" --allow-files "$ALLOW_FILES"
"$BIN" install "$@" || die "avalok-agent install failed"

if [ -n "$TOKEN" ]; then
	"$BIN" enroll --config "$CONF" --token "$TOKEN" ||
		die "enrollment failed. Check the token (tokens expire; create a new one under Fleet > Agents) and that this host can reach the server. $(proxy_hint)"
elif ! "$BIN" status --config "$CONF" --quiet >/dev/null 2>&1; then
	die "this agent is not enrolled yet: re-run with --token <TOKEN> (Fleet > Agents > Add agent)"
fi

systemctl restart avalok-agent || die "could not start the service: journalctl -u avalok-agent -n 50"

echo
# Wait up to 15s for the first connection and show the result.
"$BIN" status --config "$CONF" --wait 15s || true
echo
say "done. Logs: journalctl -u avalok-agent -f   Config: $CONF (then: systemctl reload avalok-agent)"
