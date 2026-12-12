#!/bin/sh
# shellcheck shell=bash
# =============================================================================
# Avalok one-command installer (Docker Compose, Podman Compose or Podman Quadlet)
# =============================================================================
#
#   curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh | sh -s -- --help
#
# Safe to re-run: it never overwrites an existing .env (which holds your encryption key) and
# backs files up before changing them. Run with --help for every option.
#
# AVALOK_INSTALLER_MARKER (used to detect that $0 is this script)

# --- POSIX prelude: make sure we run under bash --------------------------------------------
if [ -z "${BASH_VERSION:-}" ]; then
  if ! command -v bash >/dev/null 2>&1; then
    echo "The Avalok installer needs bash." >&2
    echo "  Fix: install it (Debian/Ubuntu: apt-get install -y bash, Alpine: apk add bash) and run again." >&2
    exit 1
  fi
  if [ -f "$0" ] && grep -q AVALOK_INSTALLER_MARKER "$0" 2>/dev/null; then
    exec bash "$0" "$@"
  fi
  # Piped into sh (curl ... | sh): the script text is not on disk, so fetch it again for bash.
  _avalok_url="${AVALOK_INSTALL_URL:-https://raw.githubusercontent.com/avalokhq/avalok/main/install.sh}"
  _avalok_tmp="$(mktemp 2>/dev/null || echo "/tmp/avalok-install.$$.sh")"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$_avalok_url" -o "$_avalok_tmp" || { echo "Could not download $_avalok_url" >&2; exit 1; }
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$_avalok_tmp" "$_avalok_url" || { echo "Could not download $_avalok_url" >&2; exit 1; }
  else
    echo "Neither curl nor wget is installed. Install one of them and run again." >&2
    exit 1
  fi
  exec bash "$_avalok_tmp" "$@"
fi

# --- From here on: bash ----------------------------------------------------------------------
set -uo pipefail

REPO="avalokhq/avalok"
RAW_BASE="https://raw.githubusercontent.com/${REPO}"
API_LATEST="https://api.github.com/repos/${REPO}/releases/latest"
HEALTH_TIMEOUT=180

# Options
ACTION="install"
RUNTIME=""
INSTALL_DIR=""
VERSION_ARG=""
PUBLIC_URL=""
PORT=""
PORT_EXPLICIT=0
EXTERNAL_DB=""
NON_INTERACTIVE=0
PURGE=0
RESET_DB=0

# State
COMPOSE=()
ENGINE=""
COMPOSE_FILE_NAME="compose.yaml"
REF=""
IMAGE_TAG=""
TS="$(date +%Y%m%d-%H%M%S)"
GENERATED_ADMIN_PW=""
QUADLET_DIR=""
SYSTEMCTL=(systemctl)
JOURNALCTL=(journalctl)
UP_OUTPUT=""
STEP=0
TOTAL_STEPS=6

# --- Output --------------------------------------------------------------------------------
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  RED=$'\033[0;31m'; GREEN=$'\033[0;32m'; YELLOW=$'\033[1;33m'; BLUE=$'\033[0;34m'
  CYAN=$'\033[0;36m'; BOLD=$'\033[1m'; DIM=$'\033[2m'; NC=$'\033[0m'
else
  RED=""; GREEN=""; YELLOW=""; BLUE=""; CYAN=""; BOLD=""; DIM=""; NC=""
fi

step()  { STEP=$((STEP + 1)); printf '\n%s[%d/%d]%s %s%s%s\n' "$BLUE" "$STEP" "$TOTAL_STEPS" "$NC" "$BOLD" "$1" "$NC"; }
ok()    { printf '  %s✓%s %s\n' "$GREEN" "$NC" "$1"; }
info()  { printf '  %s•%s %s\n' "$CYAN" "$NC" "$1"; }
warn()  { printf '  %s!%s %s\n' "$YELLOW" "$NC" "$1"; }
hint()  { printf '    %s%s%s\n' "$DIM" "$1" "$NC"; }
# die "what went wrong" "how to fix line 1" "line 2" ...
die() {
  printf '\n  %s✗ %s%s\n' "$RED" "$1" "$NC" >&2
  shift
  if [ $# -gt 0 ]; then
    printf '  %sHow to fix:%s\n' "$BOLD" "$NC" >&2
    local l
    for l in "$@"; do printf '    %s\n' "$l" >&2; done
  fi
  printf '\n' >&2
  exit 1
}
section() { printf '\n%s──── %s ────%s\n' "$BOLD" "$1" "$NC"; }

have() { command -v "$1" >/dev/null 2>&1; }

usage() {
  cat <<EOF
${BOLD}Avalok installer${NC}

Usage:
  curl -fsSL ${RAW_BASE}/main/install.sh | sh -s -- [options]
  sh install.sh [options]

Install options:
  --runtime NAME       Force a runtime: docker | podman | quadlet
                       (default: auto-detect docker, then podman compose, then Quadlet)
  --dir PATH           Install directory (default: /opt/avalok as root, ~/avalok otherwise)
  --version X.Y.Z      Avalok version to install (default: latest release)
  --public-url URL     Address users open in the browser (default: http://<this-ip>:<port>)
  --port N             Host port for the web UI (default: 8080)
  --external-db URL    Use your own PostgreSQL instead of the bundled one, e.g.
                       postgres://avalok:PASS@db.example.com:5432/avalok?sslmode=require
  --non-interactive    Never prompt; use defaults and flags (also: -y, --yes)

Maintenance:
  --upgrade            Update compose/unit files and images, keep .env and data
  --reset-db           DELETE the bundled database and start fresh (asks first; backs up)
  --uninstall          Stop and remove the containers (keeps data and .env)
  --purge              With --uninstall: also delete the database volume and install dir
  -h, --help           Show this help

Environment:
  NO_COLOR=1           Disable colors
  AVALOK_INSTALL_URL   Where to re-download this script when piped into a non-bash sh

Examples:
  curl -fsSL ${RAW_BASE}/main/install.sh | sh
  curl -fsSL ${RAW_BASE}/main/install.sh | sh -s -- --public-url https://avalok.example.com --port 8081
  sh install.sh --upgrade
  sh install.sh --uninstall --purge
EOF
}

# --- Argument parsing ----------------------------------------------------------------------
need_arg() {
  if [ $# -lt 2 ] || [ -z "$2" ] || [ "${2#--}" != "$2" ]; then
    die "Option $1 needs a value." "Example: $1 <value>   (see --help)"
  fi
}

while [ $# -gt 0 ]; do
  case "$1" in
    --runtime)          need_arg "$@"; RUNTIME="$2"; shift 2 ;;
    --runtime=*)        RUNTIME="${1#*=}"; shift ;;
    --dir)              need_arg "$@"; INSTALL_DIR="$2"; shift 2 ;;
    --dir=*)            INSTALL_DIR="${1#*=}"; shift ;;
    --version)          need_arg "$@"; VERSION_ARG="$2"; shift 2 ;;
    --version=*)        VERSION_ARG="${1#*=}"; shift ;;
    --public-url)       need_arg "$@"; PUBLIC_URL="$2"; shift 2 ;;
    --public-url=*)     PUBLIC_URL="${1#*=}"; shift ;;
    --port)             need_arg "$@"; PORT="$2"; PORT_EXPLICIT=1; shift 2 ;;
    --port=*)           PORT="${1#*=}"; PORT_EXPLICIT=1; shift ;;
    --external-db)      need_arg "$@"; EXTERNAL_DB="$2"; shift 2 ;;
    --external-db=*)    EXTERNAL_DB="${1#*=}"; shift ;;
    --non-interactive|-y|--yes) NON_INTERACTIVE=1; shift ;;
    --upgrade)          ACTION="upgrade"; shift ;;
    --uninstall)        ACTION="uninstall"; shift ;;
    --purge)            PURGE=1; shift ;;
    --reset-db)         RESET_DB=1; shift ;;
    -h|--help)          usage; exit 0 ;;
    *) die "Unknown option: $1" "Run with --help to see the supported options." ;;
  esac
done

case "$RUNTIME" in
  ""|docker|podman|quadlet) ;;
  *) die "--runtime must be docker, podman or quadlet (got '$RUNTIME')." ;;
esac
if [ -n "$PORT" ]; then
  case "$PORT" in
    ''|*[!0-9]*) die "--port must be a number (got '$PORT')." ;;
  esac
  { [ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ]; } || die "--port must be between 1 and 65535."
fi
if [ "$PURGE" = 1 ] && [ "$ACTION" != "uninstall" ]; then
  die "--purge only makes sense together with --uninstall." "Run: sh install.sh --uninstall --purge"
fi

INTERACTIVE=0
if [ "$NON_INTERACTIVE" = 0 ] && { : </dev/tty; } 2>/dev/null; then INTERACTIVE=1; fi

# ask "Question" "default" -> echoes answer
ask() {
  local reply=""
  if [ "$INTERACTIVE" = 1 ]; then
    printf '  %s?%s %s %s[%s]%s: ' "$CYAN" "$NC" "$1" "$DIM" "$2" "$NC" >/dev/tty
    IFS= read -r reply </dev/tty || reply=""
  fi
  printf '%s' "${reply:-$2}"
}
# confirm "Question" -> 0 if yes (default no). Non-interactive answers no.
confirm() {
  local reply=""
  [ "$INTERACTIVE" = 1 ] || return 1
  printf '  %s?%s %s %s[y/N]%s: ' "$CYAN" "$NC" "$1" "$DIM" "$NC" >/dev/tty
  IFS= read -r reply </dev/tty || return 1
  case "$reply" in y|Y|yes|YES|Yes) return 0 ;; *) return 1 ;; esac
}

# --- Helpers -------------------------------------------------------------------------------
fetch() { # fetch URL OUTFILE
  if have curl; then
    curl -fsSL --retry 3 --connect-timeout 10 -o "$2" "$1"
  elif have wget; then
    wget -q -T 20 -O "$2" "$1"
  else
    return 127
  fi
}
fetch_stdout() {
  if have curl; then curl -fsSL --retry 2 --connect-timeout 10 "$1"
  elif have wget; then wget -q -T 20 -O - "$1"
  else return 127; fi
}
http_ok() {
  if have curl; then curl -fsS -m 3 -o /dev/null "$1" 2>/dev/null
  elif have wget; then wget -q -T 3 -O /dev/null "$1" 2>/dev/null
  else return 1; fi
}

gen_kek() {
  if have openssl; then openssl rand -base64 32 | tr -d '\n'
  else head -c 32 /dev/urandom | base64 | tr -d '\n'; fi
}
gen_password() { # alphanumeric, safe in URLs, .env files and shells
  local n="${1:-32}"
  if have openssl; then openssl rand -hex "$((n / 2))"
  else LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom 2>/dev/null | head -c "$n"; fi
}

# set_env KEY VALUE FILE: replace "KEY=..." or a commented "# KEY=..." line, else append.
set_env() {
  local tmp
  tmp="$(mktemp "${3}.XXXXXX")" || return 1
  K="$1" V="$2" awk '
    BEGIN { k = ENVIRON["K"]; v = ENVIRON["V"]; done = 0 }
    !done && ($0 ~ "^" k "=" || $0 ~ "^# *" k "=") { print k "=" v; done = 1; next }
    { print }
    END { if (!done) print k "=" v }
  ' "$3" >"$tmp" && cat "$tmp" >"$3"
  local rc=$?
  rm -f "$tmp"
  return $rc
}
get_env() { # get_env KEY FILE
  [ -f "$2" ] || return 0
  sed -n "s/^$1=//p" "$2" | tail -n 1 | sed -e "s/^['\"]//" -e "s/['\"]\$//"
}

backup() { # backup FILE: copy into $INSTALL_DIR/backups with a timestamp
  [ -f "$1" ] || return 0
  mkdir -p "$INSTALL_DIR/backups"
  cp -p "$1" "$INSTALL_DIR/backups/$(basename "$1").$TS" && info "Backed up $(basename "$1") to backups/$(basename "$1").$TS"
}

# install_file SRC DEST: replace DEST only if different, backing up the old one.
install_file() {
  if [ -f "$2" ] && cmp -s "$1" "$2"; then return 0; fi
  [ -f "$2" ] && backup "$2"
  cp "$1" "$2"
}

detect_ip() {
  local ip=""
  if have ip; then
    ip="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i <= NF; i++) if ($i == "src") { print $(i + 1); exit }}')"
  fi
  if [ -z "$ip" ] && have hostname; then ip="$(hostname -I 2>/dev/null | awk '{print $1}')"; fi
  if [ -z "$ip" ] && have ipconfig; then ip="$(ipconfig getifaddr en0 2>/dev/null || true)"; fi
  printf '%s' "${ip:-127.0.0.1}"
}

port_in_use() {
  local p="$1"
  if have ss; then
    ss -ltn 2>/dev/null | awk 'NR > 1 {print $4}' | grep -Eq "[:.]${p}\$"
  elif have netstat; then
    netstat -ltn 2>/dev/null | awk '{print $4}' | grep -Eq "[:.]${p}\$"
  elif have lsof; then
    lsof -nP -iTCP:"$p" -sTCP:LISTEN >/dev/null 2>&1
  else
    (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null
  fi
}
port_owner() {
  if have ss; then ss -ltnp 2>/dev/null | awk -v p=":$1\$" '$4 ~ p {print $NF}' | head -n 1; fi
}
free_port_after() {
  local p=$(( $1 + 1 ))
  while [ "$p" -le $(( $1 + 50 )) ]; do
    port_in_use "$p" || { printf '%s' "$p"; return 0; }
    p=$((p + 1))
  done
  return 1
}

is_root() { [ "$(id -u)" -eq 0 ]; }

podman_rootless() { [ "$ENGINE" = "podman" ] && ! is_root; }

unprivileged_port_start() {
  local v
  v="$(cat /proc/sys/net/ipv4/ip_unprivileged_port_start 2>/dev/null || echo 1024)"
  printf '%s' "${v:-1024}"
}

selinux_enforcing() { have getenforce && [ "$(getenforce 2>/dev/null)" = "Enforcing" ]; }

version_ge() { # version_ge 5.0.1 5.0
  [ "$(printf '%s\n%s\n' "$2" "$1" | sort -V | head -n 1)" = "$2" ]
}

# --- Runtime detection ---------------------------------------------------------------------
docker_is_podman() { docker --version 2>/dev/null | grep -qi podman; }

check_docker_daemon() {
  local out
  out="$(docker info 2>&1 >/dev/null)" && return 0
  if printf '%s' "$out" | grep -qi "permission denied"; then
    die "Docker is installed but your user may not talk to it (permission denied on the Docker socket)." \
      "Either run the installer with sudo, or add yourself to the docker group:" \
      "  sudo usermod -aG docker \"\$USER\" && newgrp docker" \
      "then run the installer again."
  fi
  die "Docker is installed but the Docker daemon is not running." \
    "Start it:  sudo systemctl enable --now docker" \
    "(Docker Desktop: start the Docker Desktop app.) Then run the installer again." \
    "Docker said: $(printf '%s' "$out" | head -n 1)"
}

detect_docker() {
  have docker || return 1
  docker_is_podman && return 1
  if docker compose version >/dev/null 2>&1; then
    COMPOSE=(docker compose)
  elif have docker-compose && docker-compose version >/dev/null 2>&1; then
    local v
    v="$(docker-compose version --short 2>/dev/null || echo 0)"
    case "$v" in
      1.*) warn "Found docker-compose $v (v1, end of life). It does not support this compose file."
           hint "Install the Compose plugin: https://docs.docker.com/compose/install/linux/"
           return 1 ;;
    esac
    COMPOSE=(docker-compose)
  else
    return 1
  fi
  ENGINE="docker"
  return 0
}

detect_podman_compose() {
  have podman || return 1
  if podman compose version >/dev/null 2>&1; then
    COMPOSE=(podman compose)
  elif have podman-compose; then
    COMPOSE=(podman-compose)
  else
    return 1
  fi
  ENGINE="podman"
  return 0
}

podman_version() { podman version --format '{{.Client.Version}}' 2>/dev/null || podman --version 2>/dev/null | awk '{print $NF}'; }

detect_quadlet() {
  have podman || return 1
  [ -d /run/systemd/system ] || return 1
  version_ge "$(podman_version)" "5.0" || return 1
  if is_root; then
    QUADLET_DIR="/etc/containers/systemd"
    SYSTEMCTL=(systemctl); JOURNALCTL=(journalctl)
  else
    systemctl --user show-environment >/dev/null 2>&1 || return 1
    QUADLET_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/containers/systemd"
    SYSTEMCTL=(systemctl --user); JOURNALCTL=(journalctl --user)
  fi
  ENGINE="podman"
  return 0
}

select_runtime() {
  case "$RUNTIME" in
    docker)
      have docker || die "--runtime docker was requested but docker is not installed." \
        "Install Docker Engine: curl -fsSL https://get.docker.com | sh" \
        "or pick another runtime: --runtime podman | quadlet"
      detect_docker || die "Docker is installed but the Compose plugin is missing." \
        "Debian/Ubuntu: sudo apt-get install -y docker-compose-plugin" \
        "Fedora/RHEL:   sudo dnf install -y docker-compose-plugin" \
        "Other: https://docs.docker.com/compose/install/linux/"
      check_docker_daemon ;;
    podman)
      have podman || die "--runtime podman was requested but podman is not installed." \
        "Debian/Ubuntu: sudo apt-get install -y podman podman-compose" \
        "Fedora/RHEL:   sudo dnf install -y podman podman-compose"
      detect_podman_compose || die "Podman is installed but no compose tool was found." \
        "Install podman-compose: sudo apt-get install -y podman-compose  (or: sudo dnf install -y podman-compose, or: pipx install podman-compose)" \
        "Or use systemd units instead: --runtime quadlet (needs Podman 5+)" ;;
    quadlet)
      have podman || die "--runtime quadlet was requested but podman is not installed." \
        "Install Podman 5+: sudo apt-get install -y podman  (or: sudo dnf install -y podman)"
      detect_quadlet || die "Podman Quadlet is not usable here." \
        "Quadlet with pods needs Podman 5.0+ (found: $(podman_version))" \
        "and systemd (for a non-root user, a real login session: log in over SSH, not with su)." \
        "Alternative: --runtime podman (uses podman-compose)" ;;
    "")
      if detect_docker; then
        RUNTIME="docker"; check_docker_daemon
      elif detect_podman_compose; then
        RUNTIME="podman"
      elif detect_quadlet; then
        RUNTIME="quadlet"
      elif have docker || have podman; then
        die "Found a container engine but no way to run a compose file." \
          "Docker: install the Compose plugin (sudo apt-get install -y docker-compose-plugin)" \
          "Podman: install podman-compose (sudo apt-get install -y podman-compose), or upgrade to Podman 5+ to use Quadlet"
      else
        die "Neither Docker nor Podman is installed." \
          "Docker (recommended):  curl -fsSL https://get.docker.com | sh" \
          "Podman:                sudo apt-get install -y podman podman-compose   (or: sudo dnf install -y podman podman-compose)" \
          "Then run this installer again."
      fi ;;
  esac
}

runtime_label() {
  case "$RUNTIME" in
    docker)  printf 'Docker (%s)' "${COMPOSE[*]}" ;;
    podman)  printf 'Podman (%s)' "${COMPOSE[*]}" ;;
    quadlet) printf 'Podman Quadlet (systemd%s, units in %s)' "$(is_root || printf ' --user')" "$QUADLET_DIR" ;;
  esac
}

# --- Compose / Quadlet wrappers -------------------------------------------------------------
compose() { (cd "$INSTALL_DIR" && "${COMPOSE[@]}" -f "$COMPOSE_FILE_NAME" "$@"); }

avalok_container_id() {
  if [ "$RUNTIME" = "quadlet" ]; then
    podman ps -aq --filter name='^avalok$' 2>/dev/null | head -n 1
  else
    "$ENGINE" ps -aq --filter label=com.docker.compose.project=avalok --filter label=com.docker.compose.service=avalok 2>/dev/null | head -n 1
  fi
}

STATE_FILE() { printf '%s/.install-state' "$INSTALL_DIR"; }
save_state() {
  {
    echo "# Written by install.sh; used by --upgrade and --uninstall."
    echo "RUNTIME=$RUNTIME"
    echo "COMPOSE_FILE_NAME=$COMPOSE_FILE_NAME"
    echo "QUADLET_DIR=$QUADLET_DIR"
  } >"$(STATE_FILE)"
}
load_state() {
  local f; f="$(STATE_FILE)"
  [ -f "$f" ] || return 1
  [ -n "$RUNTIME" ] || RUNTIME="$(get_env RUNTIME "$f")"
  COMPOSE_FILE_NAME="$(get_env COMPOSE_FILE_NAME "$f")"
  COMPOSE_FILE_NAME="${COMPOSE_FILE_NAME:-compose.yaml}"
  return 0
}

env_file_path() {
  if [ "$RUNTIME" = "quadlet" ]; then printf '%s/avalok.env' "$INSTALL_DIR"; else printf '%s/.env' "$INSTALL_DIR"; fi
}

# --- Version / downloads -------------------------------------------------------------------
resolve_version() {
  case "$VERSION_ARG" in
    main|edge)
      REF="main"; IMAGE_TAG="latest"
      warn "Using files from the main branch with the 'latest' image." ;;
    latest|"")
      local json tag
      json="$(fetch_stdout "$API_LATEST" 2>/dev/null || true)"
      tag="$(printf '%s' "$json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
      if [ -n "$tag" ]; then
        REF="$tag"; IMAGE_TAG="${tag#v}"
        ok "Latest release: $tag"
      else
        REF="main"; IMAGE_TAG="latest"
        warn "Could not read the latest release from GitHub (offline, rate-limited, or no release yet)."
        hint "Falling back to the main branch files and the 'latest' image. Pin one with --version X.Y.Z."
      fi ;;
    *)
      REF="v${VERSION_ARG#v}"; IMAGE_TAG="${VERSION_ARG#v}"
      ok "Requested version: $REF" ;;
  esac
}

download_files() {
  local tmpdir src files f
  tmpdir="$(mktemp -d)" || die "Could not create a temporary directory."
  # shellcheck disable=SC2064
  trap "rm -rf '$tmpdir'" EXIT
  if [ "$RUNTIME" = "quadlet" ]; then
    src="deploy/podman"; files=(avalok.pod avalok.container avalok-postgres.container avalok-pgdata.volume avalok.env)
  else
    src="deploy/compose"; files=(compose.yaml compose.external-db.yaml .env.example)
  fi
  for f in "${files[@]}"; do
    if ! fetch "${RAW_BASE}/${REF}/${src}/${f}" "$tmpdir/$f" || [ ! -s "$tmpdir/$f" ]; then
      if [ "$REF" != "main" ] && [ -z "$VERSION_ARG" ]; then
        warn "Release $REF has no ${src}/${f}; using the main branch copy."
        fetch "${RAW_BASE}/main/${src}/${f}" "$tmpdir/$f" && [ -s "$tmpdir/$f" ] && continue
      fi
      die "Could not download ${src}/${f} for ${REF}." \
        "Check the version exists: https://github.com/${REPO}/releases" \
        "Check that this machine can reach raw.githubusercontent.com (proxy? set HTTPS_PROXY)."
    fi
  done
  if [ "$RUNTIME" = "quadlet" ]; then
    mv "$tmpdir/avalok.env" "$tmpdir/avalok.env.example"
    install_file "$tmpdir/avalok.env.example" "$INSTALL_DIR/avalok.env.example"
    mkdir -p "$INSTALL_DIR/units"
    for f in avalok.pod avalok.container avalok-postgres.container avalok-pgdata.volume; do
      install_file "$tmpdir/$f" "$INSTALL_DIR/units/$f"
    done
  else
    for f in "${files[@]}"; do install_file "$tmpdir/$f" "$INSTALL_DIR/$f"; done
    if [ "$ENGINE" = "podman" ] && ! version_ge "$(podman_version)" "5.3"; then
      # Older Podman does not understand "host-gateway"; it adds host.containers.internal itself.
      awk '/# >>> host-gateway/ {skip = 1} !skip {print} /# <<< host-gateway/ {skip = 0}' \
        "$INSTALL_DIR/compose.external-db.yaml" >"$tmpdir/ext.yaml" && cat "$tmpdir/ext.yaml" >"$INSTALL_DIR/compose.external-db.yaml"
    fi
  fi
  rm -rf "$tmpdir"
  trap - EXIT
  ok "Downloaded deployment files ($REF) into $INSTALL_DIR"
}

# --- Quadlet ---------------------------------------------------------------------------------
render_quadlet_units() {
  local f out
  mkdir -p "$QUADLET_DIR" || die "Could not create $QUADLET_DIR."
  for f in avalok.pod avalok.container avalok-postgres.container avalok-pgdata.volume; do
    if [ -n "$EXTERNAL_DB" ] || [ "$(get_env AVALOK_DATABASE_URL "$(env_file_path)")" != "" ]; then
      case "$f" in avalok-postgres.container|avalok-pgdata.volume) continue ;; esac
    fi
    out="$(mktemp)"
    awk -v envf="$INSTALL_DIR/avalok.env" -v tag="$IMAGE_TAG" -v port="$PORT" -v ext="${EXTERNAL_DB:+1}" '
      /^EnvironmentFile=/ { print "EnvironmentFile=" envf; next }
      /^Image=ghcr\.io\/avalokhq\/avalok:/ { print "Image=ghcr.io/avalokhq/avalok:" tag; next }
      /^PublishPort=/ { print "PublishPort=" port ":8080"; next }
      ext == "1" && /^(Requires|After)=avalok-postgres\.service/ { next }
      { print }
    ' "$INSTALL_DIR/units/$f" >"$out"
    if [ -f "$QUADLET_DIR/$f" ] && ! cmp -s "$out" "$QUADLET_DIR/$f"; then backup "$QUADLET_DIR/$f"; fi
    cp "$out" "$QUADLET_DIR/$f"; rm -f "$out"
  done
  "${SYSTEMCTL[@]}" daemon-reload || die "systemctl daemon-reload failed." \
    "Check the units: /usr/libexec/podman/quadlet -dryrun $(is_root || printf -- '-user')"
  "${SYSTEMCTL[@]}" cat avalok.service >/dev/null 2>&1 || die "systemd did not generate avalok.service from the Quadlet files." \
    "Check for errors: /usr/libexec/podman/quadlet -dryrun $(is_root || printf -- '-user')" \
    "Quadlet .pod files need Podman 5.0+ (found $(podman_version))."
  ok "Installed Quadlet units into $QUADLET_DIR"
}

enable_rootless_persistence() {
  is_root && return 0
  [ "$ENGINE" = "podman" ] || return 0
  if have loginctl && [ "$(loginctl show-user "${USER:-$(id -un)}" -p Linger --value 2>/dev/null)" != "yes" ]; then
    if loginctl enable-linger "${USER:-$(id -un)}" >/dev/null 2>&1; then
      ok "Enabled lingering so Avalok keeps running after you log out"
    else
      warn "Avalok will stop when you log out until lingering is enabled:"
      hint "sudo loginctl enable-linger ${USER:-$(id -un)}"
    fi
  fi
  if [ "$RUNTIME" = "podman" ] && systemctl --user show-environment >/dev/null 2>&1; then
    if systemctl --user enable podman-restart.service >/dev/null 2>&1; then
      ok "Enabled podman-restart.service so containers come back after a reboot"
    else
      warn "Could not enable podman-restart.service; containers won't restart after a reboot."
      hint "systemctl --user enable podman-restart.service"
    fi
  fi
}

# --- Start / wait / diagnose ------------------------------------------------------------------
start_stack() {
  if [ "$RUNTIME" = "quadlet" ]; then
    info "Pulling images (first time can take a minute)..."
    podman pull "ghcr.io/avalokhq/avalok:${IMAGE_TAG}" >/dev/null || pull_failed
    if [ -z "$EXTERNAL_DB" ]; then podman pull docker.io/library/postgres:17-alpine >/dev/null || pull_failed; fi
    UP_OUTPUT="$("${SYSTEMCTL[@]}" restart avalok.service 2>&1)" || {
      printf '%s\n' "$UP_OUTPUT"
      return 1
    }
  else
    info "Pulling images (first time can take a minute)..."
    compose pull || pull_failed
    UP_OUTPUT="$(compose up -d 2>&1)"
    local rc=$?
    printf '%s\n' "$UP_OUTPUT" | sed 's/^/    /'
    [ $rc -eq 0 ] || return 1
  fi
  ok "Started"
  return 0
}

pull_failed() {
  die "Could not pull the Avalok images." \
    "Check the version exists: https://github.com/${REPO}/pkgs/container/avalok (tag: ${IMAGE_TAG})" \
    "Check internet / proxy access to ghcr.io and docker.io (corporate proxy? configure it for $ENGINE)." \
    "Docker Hub rate limit? Log in: $ENGINE login docker.io"
}

health_url() {
  local bind
  bind="$(get_env AVALOK_BIND_ADDRESS "$(env_file_path)")"
  case "$bind" in ""|0.0.0.0|"::") bind="127.0.0.1" ;; esac
  printf 'http://%s:%s/healthz' "$bind" "$PORT"
}

wait_healthy() {
  local url start elapsed spin="|/-\\" i=0 cid rc
  url="$(health_url)"
  start=$SECONDS
  while :; do
    elapsed=$((SECONDS - start))
    if http_ok "$url"; then
      [ -t 1 ] && printf '\r\033[K'
      ok "Avalok is healthy (${elapsed}s)"
      return 0
    fi
    if [ "$elapsed" -ge "$HEALTH_TIMEOUT" ]; then
      [ -t 1 ] && printf '\r\033[K'
      warn "Avalok did not become healthy within ${HEALTH_TIMEOUT}s."
      return 1
    fi
    # Bail out early on a crash loop instead of waiting the full timeout.
    if [ $((i % 10)) -eq 9 ]; then
      cid="$(avalok_container_id)"
      if [ -n "$cid" ]; then
        rc="$("$ENGINE" inspect -f '{{.RestartCount}}' "$cid" 2>/dev/null || echo 0)"
        if [ "${rc:-0}" -ge 3 ] 2>/dev/null; then
          [ -t 1 ] && printf '\r\033[K'
          warn "The Avalok container keeps restarting (${rc} restarts)."
          return 1
        fi
      fi
    fi
    if [ -t 1 ]; then
      printf '\r  %s%s%s Waiting for Avalok at %s ... %ds ' "$CYAN" "${spin:$((i % 4)):1}" "$NC" "$url" "$elapsed"
    elif [ $((i % 15)) -eq 0 ]; then
      info "Waiting for Avalok at $url ... ${elapsed}s"
    fi
    i=$((i + 1))
    sleep 1
  done
}

run_doctor() {
  if [ "$RUNTIME" = "quadlet" ]; then
    podman exec avalok /avalok doctor 2>&1 && return 0
    podman run --rm --pod avalok --env-file "$INSTALL_DIR/avalok.env" \
      -e AVALOK_DATABASE_HOST=127.0.0.1 "ghcr.io/avalokhq/avalok:${IMAGE_TAG}" doctor 2>&1
  else
    compose exec -T avalok /avalok doctor 2>&1 && return 0
    if [ "$ENGINE" = "docker" ]; then
      compose run --rm --no-deps -T avalok doctor 2>&1
    else
      compose run --rm --no-deps avalok doctor 2>&1
    fi
  fi
}

diagnose() {
  local logs doctor svc envf dburl
  envf="$(env_file_path)"
  printf '\n%s%sAvalok did not start correctly. Here is what we know:%s\n' "$RED" "$BOLD" "$NC"

  section "Containers"
  if [ "$RUNTIME" = "quadlet" ]; then
    podman ps -a --pod --filter pod=avalok 2>&1
    "${SYSTEMCTL[@]}" --no-pager status avalok.service avalok-postgres.service 2>&1 | head -n 30
  else
    compose ps 2>&1
  fi

  logs=""
  for svc in avalok postgres; do
    if [ "$RUNTIME" = "quadlet" ]; then
      local cname="avalok"; [ "$svc" = "postgres" ] && cname="avalok-postgres"
      podman container exists "$cname" 2>/dev/null || continue
      section "Last 50 log lines: $cname"
      local l; l="$(podman logs --tail 50 "$cname" 2>&1)"
    else
      [ "$svc" = "postgres" ] && [ "$COMPOSE_FILE_NAME" != "compose.yaml" ] && continue
      section "Last 50 log lines: $svc"
      local l; l="$(compose logs --no-color --tail 50 "$svc" 2>&1)"
    fi
    printf '%s\n' "$l"
    logs="$logs"$'\n'"$l"
  done

  section "avalok doctor"
  doctor="$(run_doctor)"
  printf '%s\n' "${doctor:-"(could not run avalok doctor)"}"

  local all="$logs"$'\n'"$doctor"$'\n'"$UP_OUTPUT"
  section "Likely causes and fixes"
  local found=0
  if printf '%s' "$all" | grep -qiE 'address already in use|port is already allocated|bind: address|cannot listen on the tcp port'; then
    found=1
    warn "Port $PORT is already used by another program."
    hint "Pick another port: sh install.sh --port $(free_port_after "$PORT" || echo 8081)"
    hint "Or see what holds it: sudo ss -ltnp | grep :$PORT"
  fi
  if printf '%s' "$all" | grep -qiE 'password authentication failed|SQLSTATE 28P01'; then
    found=1
    warn "The database rejected Avalok's password."
    hint "Most likely the database volume was created earlier (by a previous install) with a different"
    hint "password than the one now in $(basename "$envf"). Postgres keeps the old password in its data."
    hint "Keep your data: put the old password back into $envf (check backups/), or set the new one"
    if [ "$RUNTIME" = "quadlet" ]; then
      hint "  inside the DB: podman exec avalok-postgres psql -U avalok -c \"ALTER USER avalok PASSWORD '<value of AVALOK_DATABASE_PASSWORD>'\""
    else
      hint "  inside the DB: cd $INSTALL_DIR && ${COMPOSE[*]} exec postgres psql -U avalok -c \"ALTER USER avalok PASSWORD '<value of AVALOK_DATABASE_PASSWORD>'\""
    fi
    hint "Start over (DELETES all Avalok data, keeps a SQL backup): sh install.sh --reset-db"
  fi
  dburl="$(get_env AVALOK_DATABASE_URL "$envf")"
  if printf '%s' "$all" | grep -qiE 'connection refused|connect: connection|dial tcp'; then
    if printf '%s' "$dburl" | grep -qE '@(localhost|127\.0\.0\.1|\[::1\])'; then
      found=1
      warn "AVALOK_DATABASE_URL points at localhost. Inside a container, localhost is the container itself."
      hint "For a database on this host use host.docker.internal (Docker) or host.containers.internal (Podman),"
      hint "and make Postgres listen beyond 127.0.0.1 (listen_addresses, pg_hba.conf). See compose.external-db.yaml."
    elif [ -n "$dburl" ]; then
      found=1
      warn "Avalok cannot reach your external database."
      hint "Check host/port, firewalls and security groups allow this machine to reach it."
    fi
  fi
  if printf '%s' "$all" | grep -qiE 'no such host|server misbehaving|could not translate host name|lookup .* on'; then
    found=1
    warn "A host name could not be resolved (DNS)."
    hint "Check the database host name in $envf and this machine's DNS settings."
  fi
  if printf '%s' "$all" | grep -qiE 'x509|certificate|sslmode|SSL is not enabled|no pg_hba.conf entry'; then
    found=1
    warn "Database TLS / access rules problem."
    hint "Managed databases usually need sslmode=require. Self-hosted without TLS: sslmode=disable."
    hint "'no pg_hba.conf entry': allow this host in the server's pg_hba.conf."
  fi
  if printf '%s' "$all" | grep -qiE 'AVALOK_SECRETS_KEK|encryption key|decrypt'; then
    found=1
    warn "Encryption key problem (AVALOK_SECRETS_KEK)."
    hint "It must be the same base64 32-byte key used when the data was created. Look in backups/ for the old .env."
  fi
  if printf '%s' "$all" | grep -qiE 'manifest unknown|not found: manifest|unauthorized|denied: '; then
    found=1
    warn "The image ghcr.io/avalokhq/avalok:${IMAGE_TAG} could not be pulled."
    hint "Check the version exists, or use --version with a published release."
  fi
  if [ "$ENGINE" = "podman" ] && printf '%s' "$all" | grep -qi 'permission denied' && selinux_enforcing; then
    found=1
    warn "SELinux is enforcing and blocked file access."
    hint "Named volumes are fine. If you added host directory mounts, add :Z to them (e.g. ./data:/data:Z)."
  fi
  if podman_rootless && [ "$PORT" -lt "$(unprivileged_port_start)" ]; then
    found=1
    warn "Rootless Podman cannot bind port $PORT (below $(unprivileged_port_start))."
    hint "Use a port >= 1024 (e.g. --port 8080) behind a reverse proxy, or allow it:"
    hint "sudo sysctl -w net.ipv4.ip_unprivileged_port_start=$PORT  (persist in /etc/sysctl.d/)"
  fi
  if printf '%s' "$all" | grep -qi 'no space left'; then
    found=1
    warn "The disk is full."
    hint "Free space ($ENGINE system prune) and run the installer again."
  fi
  if [ "$found" = 0 ]; then
    info "No known pattern matched. Read the logs above (the first error usually explains it)."
  fi
  printf '\n  Your settings are kept in %s. After fixing, just run the installer again.\n' "$envf"
  if [ "$RUNTIME" = "quadlet" ]; then
    printf '  Full logs: %s -u avalok.service -n 200 --no-pager\n' "${JOURNALCTL[*]}"
  else
    printf '  Full logs: cd %s && %s logs avalok\n' "$INSTALL_DIR" "${COMPOSE[*]}"
  fi
  printf '  Report a bug: https://github.com/%s/issues\n\n' "$REPO"
  exit 1
}

# --- Database backup / reset ------------------------------------------------------------------
dump_db() { # dump_db OUTFILE: best effort, uses the container's local (trusted) socket
  local user db
  user="$(get_env AVALOK_DATABASE_USER "$(env_file_path)")"; user="${user:-avalok}"
  db="$(get_env AVALOK_DATABASE_NAME "$(env_file_path)")"; db="${db:-avalok}"
  mkdir -p "$(dirname "$1")"
  if [ "$RUNTIME" = "quadlet" ]; then
    podman exec avalok-postgres pg_dump -U "$user" "$db" >"$1" 2>/dev/null
  else
    compose exec -T postgres pg_dump -U "$user" "$db" >"$1" 2>/dev/null
  fi
  if [ -s "$1" ]; then ok "Database backup: $1"; return 0; fi
  rm -f "$1"; return 1
}

do_reset_db() {
  [ "$COMPOSE_FILE_NAME" = "compose.yaml" ] || [ "$RUNTIME" = "quadlet" ] || die "--reset-db only applies to the bundled database." \
    "You are using an external database; reset it with your database tools."
  printf '\n  %s%sThis DELETES the bundled database: all services, sources, users and stored credentials.%s\n' "$RED" "$BOLD" "$NC"
  if [ "$RESET_CONFIRMED" = 1 ]; then
    :
  elif [ "$INTERACTIVE" = 1 ]; then
    local reply
    printf '  Type %sreset%s to continue: ' "$BOLD" "$NC" >/dev/tty
    IFS= read -r reply </dev/tty || reply=""
    [ "$reply" = "reset" ] || die "Cancelled; nothing was changed."
  else
    warn "--reset-db with --non-interactive: proceeding without a prompt."
  fi
  backup "$(env_file_path)"
  # The postgres image trusts local socket connections, so a dump works even when the password
  # in the env file no longer matches. Start just the database for it if needed.
  if [ "$RUNTIME" = "quadlet" ]; then
    "${SYSTEMCTL[@]}" start avalok-postgres.service >/dev/null 2>&1
  else
    compose up -d postgres >/dev/null 2>&1 && sleep 5
  fi
  dump_db "$INSTALL_DIR/backups/avalok-db.$TS.sql" || warn "Could not dump the old database (it may be empty or broken); continuing."
  if [ "$RUNTIME" = "quadlet" ]; then
    "${SYSTEMCTL[@]}" stop avalok.service avalok-postgres.service >/dev/null 2>&1
    podman rm -f avalok avalok-postgres >/dev/null 2>&1
    podman volume rm -f avalok-pgdata >/dev/null 2>&1
  else
    compose down -v >/dev/null 2>&1
    "$ENGINE" volume rm -f avalok_pgdata >/dev/null 2>&1
  fi
  ok "Database deleted. It will be recreated with the password in $(basename "$(env_file_path)")."
}

# --- Actions ---------------------------------------------------------------------------------
default_dir() {
  if is_root; then printf '/opt/avalok'; else printf '%s/avalok' "$HOME"; fi
}

prepare_dir() {
  INSTALL_DIR="${INSTALL_DIR:-$(default_dir)}"
  case "$INSTALL_DIR" in /*) ;; *) INSTALL_DIR="$(pwd)/$INSTALL_DIR" ;; esac
  local created=0
  [ -d "$INSTALL_DIR" ] || created=1
  if ! mkdir -p "$INSTALL_DIR" 2>/dev/null || [ ! -w "$INSTALL_DIR" ]; then
    die "Cannot write to $INSTALL_DIR." \
      "Run with sudo (installs to /opt/avalok), or choose a folder you own: --dir ~/avalok"
  fi
  [ "$created" = 1 ] && chmod 700 "$INSTALL_DIR" 2>/dev/null
  return 0
}

# A database volume left over from an earlier install keeps that install's password, so a
# fresh .env with a new password would fail with "password authentication failed".
old_volume_exists() {
  case "$RUNTIME" in
    quadlet) podman volume exists avalok-pgdata 2>/dev/null ;;
    *)       "$ENGINE" volume inspect avalok_pgdata >/dev/null 2>&1 ;;
  esac
}
RESET_CONFIRMED=0

print_banner() {
  printf '\n%s   Avalok installer%s  %slive logs for Kubernetes, VMs and object storage%s\n' "$BOLD" "$NC" "$DIM" "$NC"
}

do_install() {
  local envf existing=0 ip default_url port_default

  step "Checking prerequisites"
  have curl || have wget || die "Neither curl nor wget is installed." "Install one: sudo apt-get install -y curl"
  # Re-running over an existing install keeps its runtime unless --runtime says otherwise.
  if [ -z "$RUNTIME" ] && [ -f "${INSTALL_DIR:-$(default_dir)}/.install-state" ]; then
    RUNTIME="$(get_env RUNTIME "${INSTALL_DIR:-$(default_dir)}/.install-state")"
  fi
  select_runtime
  ok "Runtime: $(runtime_label)"
  if ! have openssl; then warn "openssl not found; using /dev/urandom for secrets (that's fine)."; fi

  step "Preparing the install directory"
  prepare_dir
  ok "Directory: $INSTALL_DIR"
  envf="$(env_file_path)"
  if [ -f "$envf" ]; then
    existing=1
    ok "Found an existing $(basename "$envf"); keeping it (your secrets stay as they are)"
    [ "$PORT_EXPLICIT" = 1 ] || PORT="$(get_env AVALOK_PORT "$envf")"
    if [ -z "$PORT" ] && [ "$RUNTIME" = "quadlet" ] && [ -f "$QUADLET_DIR/avalok.pod" ]; then
      PORT="$(sed -n 's/^PublishPort=\(.*:\)\{0,1\}\([0-9]*\):8080$/\2/p' "$QUADLET_DIR/avalok.pod" | head -n 1)"
    fi
  fi
  PORT="${PORT:-8080}"
  if [ -n "$EXTERNAL_DB" ]; then COMPOSE_FILE_NAME="compose.external-db.yaml";
  elif [ "$existing" = 1 ] && [ "$RUNTIME" != "quadlet" ]; then
    load_state || true
    local cf; cf="$(get_env COMPOSE_FILE "$envf")"; [ -n "$cf" ] && COMPOSE_FILE_NAME="$cf"
  fi

  step "Downloading Avalok"
  resolve_version
  download_files

  step "Configuring"
  if [ "$existing" = 0 ]; then
    # Port
    if port_in_use "$PORT"; then
      local alt owner
      alt="$(free_port_after "$PORT" || true)"
      owner="$(port_owner "$PORT")"
      warn "Port $PORT is already in use${owner:+ by $owner}."
      if [ "$PORT_EXPLICIT" = 1 ] || [ -z "$alt" ]; then
        die "Port $PORT is not free." "Choose another one: --port ${alt:-8081}" "Or see what uses it: sudo ss -ltnp | grep :$PORT"
      fi
      port_default="$alt"
      PORT="$(ask "Port for the web UI" "$port_default")"
      case "$PORT" in ''|*[!0-9]*) die "'$PORT' is not a port number." "Run again with --port $port_default" ;; esac
      port_in_use "$PORT" && die "Port $PORT is also in use." "Run again with --port $port_default"
      ok "Using port $PORT"
    else
      ok "Port $PORT is free"
    fi
    if podman_rootless && [ "$PORT" -lt "$(unprivileged_port_start)" ]; then
      die "Rootless Podman cannot listen on port $PORT (ports below $(unprivileged_port_start) need root)." \
        "Use --port 8080 and put a reverse proxy (Caddy/nginx) on 80/443 in front, or allow low ports:" \
        "  sudo sysctl -w net.ipv4.ip_unprivileged_port_start=$PORT   (persist it in /etc/sysctl.d/)"
    fi

    # Public URL
    ip="$(detect_ip)"
    default_url="http://${ip}:${PORT}"
    if [ -z "$PUBLIC_URL" ]; then
      if [ "$INTERACTIVE" = 1 ]; then
        hint "The public URL is the address people type in their browser (use https://... behind a proxy)."
      fi
      PUBLIC_URL="$(ask "Public URL" "$default_url")"
    fi
    PUBLIC_URL="${PUBLIC_URL%/}"
    case "$PUBLIC_URL" in
      http://?*|https://?*) ;;
      *) die "The public URL must start with http:// or https:// (got '$PUBLIC_URL')." "Example: --public-url http://${ip}:${PORT}" ;;
    esac
    ok "Public URL: $PUBLIC_URL"

    # External DB URL sanity
    if [ -n "$EXTERNAL_DB" ]; then
      case "$EXTERNAL_DB" in
        postgres://*|postgresql://*) ;;
        *) die "--external-db must be a postgres:// URL." "Example: postgres://avalok:PASSWORD@db.example.com:5432/avalok?sslmode=require" ;;
      esac
      case "$EXTERNAL_DB" in
        *[[:space:]\"\'\`]*) die "--external-db contains spaces or quotes." "URL-encode special characters in the password (e.g. a space is %20, a quote is %22)." ;;
      esac
      if printf '%s' "$EXTERNAL_DB" | grep -q '\$'; then
        EXTERNAL_DB="${EXTERNAL_DB//\$/%24}"
        info "Encoded '\$' in the database URL as %24 (Compose would treat it as a variable)."
      fi
      if printf '%s' "$EXTERNAL_DB" | grep -qE '@(localhost|127\.0\.0\.1|\[::1\])'; then
        warn "Your database URL uses localhost. Inside the container that is the container itself!"
        if [ "$ENGINE" = "podman" ]; then
          hint "Use host.containers.internal instead of localhost for a database on this host."
        else
          hint "Use host.docker.internal instead of localhost for a database on this host."
        fi
        if confirm "Replace localhost with the host alias for you?"; then
          local alias="host.docker.internal"; [ "$ENGINE" = "podman" ] && alias="host.containers.internal"
          EXTERNAL_DB="$(printf '%s' "$EXTERNAL_DB" | sed -E "s#@(localhost|127\.0\.0\.1|\[::1\])#@${alias}#")"
          ok "Database URL now uses $alias"
        fi
      fi
    fi

    # Leftover database from an earlier install?
    if [ -z "$EXTERNAL_DB" ] && [ "$RESET_DB" = 0 ] && old_volume_exists; then
      warn "A database volume from an earlier Avalok install still exists."
      hint "It only accepts the password of that install, not the new one this installer generates."
      hint "To keep that data: restore the old $(basename "$envf") into $INSTALL_DIR and run the installer again."
      if confirm "Delete the old database (a SQL backup is taken first) and start fresh?"; then
        RESET_DB=1; RESET_CONFIRMED=1
      else
        die "Stopped so the old database is not touched." \
          "Keep the data: copy the old $(basename "$envf") into $INSTALL_DIR, then run the installer again." \
          "Start fresh (deletes it, backs it up first): run the installer again with --reset-db"
      fi
    fi

    # Generate the env file from the template (never overwrite an existing one).
    local tmpl tmp
    if [ "$RUNTIME" = "quadlet" ]; then tmpl="$INSTALL_DIR/avalok.env.example"; else tmpl="$INSTALL_DIR/.env.example"; fi
    tmp="$(mktemp "$INSTALL_DIR/.env.new.XXXXXX")" || die "Could not create a temporary file in $INSTALL_DIR."
    chmod 600 "$tmp"
    cat "$tmpl" >"$tmp"
    local kek dbpw
    kek="$(gen_kek)"; dbpw="$(gen_password 32)"; GENERATED_ADMIN_PW="$(gen_password 16)"
    [ "${#kek}" -ge 40 ] || die "Could not generate an encryption key." "Install openssl (sudo apt-get install -y openssl) and run again."
    set_env AVALOK_SECRETS_KEK "$kek" "$tmp"
    set_env AVALOK_AUTH_BOOTSTRAP_PASSWORD "$GENERATED_ADMIN_PW" "$tmp"
    set_env AVALOK_PUBLIC_URL "$PUBLIC_URL" "$tmp"
    if [ "$RUNTIME" = "quadlet" ]; then
      set_env AVALOK_DATABASE_PASSWORD "$dbpw" "$tmp"
      set_env POSTGRES_PASSWORD "$dbpw" "$tmp"
      [ -n "$EXTERNAL_DB" ] && set_env AVALOK_DATABASE_URL "$EXTERNAL_DB" "$tmp"
    else
      set_env AVALOK_DATABASE_PASSWORD "$dbpw" "$tmp"
      set_env AVALOK_PORT "$PORT" "$tmp"
      set_env AVALOK_VERSION "$IMAGE_TAG" "$tmp"
      set_env COMPOSE_FILE "$COMPOSE_FILE_NAME" "$tmp"
      [ -n "$EXTERNAL_DB" ] && set_env AVALOK_DATABASE_URL "$EXTERNAL_DB" "$tmp"
    fi
    if [ -e "$envf" ]; then rm -f "$tmp"; die "$envf appeared while installing; refusing to overwrite it."; fi
    ( set -C; cat "$tmp" >"$envf" ) || { rm -f "$tmp"; die "Could not write $envf."; }
    rm -f "$tmp"
    chmod 600 "$envf"
    ok "Wrote $envf with freshly generated secrets (mode 600)"
    warn "Back up $envf somewhere safe: it holds the key that encrypts stored credentials."
  else
    ok "Using the settings in $envf"
    PUBLIC_URL="$(get_env AVALOK_PUBLIC_URL "$envf")"
    local pinned=""
    if [ "$RUNTIME" = "quadlet" ]; then
      pinned="$(sed -n 's/^Image=ghcr\.io\/avalokhq\/avalok://p' "$QUADLET_DIR/avalok.container" 2>/dev/null | head -n 1)"
    else
      pinned="$(get_env AVALOK_VERSION "$envf")"
    fi
    if [ -n "$pinned" ] && [ "$pinned" != "$IMAGE_TAG" ]; then
      info "This install runs version $pinned; keeping it. Use --upgrade to move to $IMAGE_TAG."
      IMAGE_TAG="$pinned"
    fi
  fi
  save_state

  step "Starting Avalok"
  if [ "$RUNTIME" = "quadlet" ]; then render_quadlet_units; fi
  enable_rootless_persistence
  if [ "$RESET_DB" = 1 ]; then do_reset_db; fi
  start_stack || diagnose

  step "Waiting for Avalok to become healthy"
  wait_healthy || diagnose

  print_success
}

print_success() {
  local envf pw
  envf="$(env_file_path)"
  pw="${GENERATED_ADMIN_PW:-$(get_env AVALOK_AUTH_BOOTSTRAP_PASSWORD "$envf")}"
  printf '\n%s%s  Avalok is running!%s\n\n' "$GREEN" "$BOLD" "$NC"
  printf '  %-11s %s\n' "Open:" "${BOLD}${PUBLIC_URL:-http://$(detect_ip):$PORT}${NC}"
  printf '  %-11s %s\n' "Username:" "${BOLD}admin${NC}"
  if [ -n "$pw" ]; then
    printf '  %-11s %s\n' "Password:" "${BOLD}${pw}${NC}"
    hint "            (applied on the very first start only; change it under your profile)"
  else
    printf '  %-11s %s\n' "Password:" "printed once in the logs on first start"
  fi
  printf '  %-11s %s\n' "Settings:" "$envf"
  printf '\n  %sNext steps%s\n' "$BOLD" "$NC"
  printf '   1. Back up %s (it holds the encryption key for stored credentials).\n' "$envf"
  printf '   2. Put HTTPS in front (Caddy, nginx, Traefik) and set AVALOK_PUBLIC_URL to the https:// address.\n'
  printf '   3. Add sources: Fleet > Connections (Kubernetes, S3, Azure, GCS) or Fleet > Agents to enroll VMs.\n'
  printf '   4. Set up SSO under Admin > Sign-in, then turn off the local admin login.\n'
  if have firewall-cmd && firewall-cmd --state >/dev/null 2>&1; then
    printf '   5. firewalld is active; open the port for other machines: sudo firewall-cmd --permanent --add-port=%s/tcp && sudo firewall-cmd --reload\n' "$PORT"
  elif have ufw && ufw status 2>/dev/null | grep -q 'Status: active'; then
    printf '   5. ufw is active; open the port for other machines: sudo ufw allow %s/tcp\n' "$PORT"
  fi
  printf '\n  %sManage%s\n' "$BOLD" "$NC"
  if [ "$RUNTIME" = "quadlet" ]; then
    printf '   Logs:      %s -u avalok.service -f\n' "${JOURNALCTL[*]}"
    printf '   Restart:   %s restart avalok.service\n' "${SYSTEMCTL[*]}"
    printf '   Diagnose:  podman exec avalok /avalok doctor\n'
  else
    printf '   Logs:      cd %s && %s logs -f avalok\n' "$INSTALL_DIR" "${COMPOSE[*]}"
    printf '   Restart:   cd %s && %s restart avalok\n' "$INSTALL_DIR" "${COMPOSE[*]}"
    printf '   Diagnose:  cd %s && %s exec avalok /avalok doctor\n' "$INSTALL_DIR" "${COMPOSE[*]}"
  fi
  printf '   Upgrade:   curl -fsSL %s/main/install.sh | sh -s -- --upgrade --dir %s\n' "$RAW_BASE" "$INSTALL_DIR"
  printf '   Uninstall: curl -fsSL %s/main/install.sh | sh -s -- --uninstall --dir %s\n\n' "$RAW_BASE" "$INSTALL_DIR"
}

require_existing() {
  INSTALL_DIR="${INSTALL_DIR:-$(default_dir)}"
  [ -d "$INSTALL_DIR" ] || die "No Avalok install found in $INSTALL_DIR." "Pass the right folder with --dir PATH."
  load_state || true
  if [ -z "$RUNTIME" ]; then
    if [ -f "$INSTALL_DIR/avalok.env" ]; then RUNTIME="quadlet"; elif [ -f "$INSTALL_DIR/.env" ]; then RUNTIME=""; fi
  fi
  select_runtime
  [ -f "$(env_file_path)" ] || die "No $(basename "$(env_file_path)") in $INSTALL_DIR." "Is this the right folder? Pass it with --dir PATH."
  [ "$PORT_EXPLICIT" = 1 ] || PORT="$(get_env AVALOK_PORT "$(env_file_path)")"
  if [ -z "$PORT" ] && [ "$RUNTIME" = "quadlet" ] && [ -f "$QUADLET_DIR/avalok.pod" ]; then
    PORT="$(sed -n 's/^PublishPort=\(.*:\)\{0,1\}\([0-9]*\):8080$/\2/p' "$QUADLET_DIR/avalok.pod" | head -n 1)"
  fi
  PORT="${PORT:-8080}"
  if [ "$RUNTIME" = "quadlet" ] && [ -n "$(get_env AVALOK_DATABASE_URL "$(env_file_path)")" ]; then EXTERNAL_DB="$(get_env AVALOK_DATABASE_URL "$(env_file_path)")"; fi
}

do_upgrade() {
  TOTAL_STEPS=5
  local envf old
  step "Checking the existing install"
  require_existing
  envf="$(env_file_path)"
  ok "Found $(runtime_label) install in $INSTALL_DIR"

  step "Resolving the version"
  resolve_version

  step "Backing up"
  backup "$envf"
  if [ "$COMPOSE_FILE_NAME" = "compose.yaml" ] || [ "$RUNTIME" = "quadlet" ]; then
    dump_db "$INSTALL_DIR/backups/avalok-db.$TS.sql" || warn "Could not dump the database before upgrading (is it running?)."
  fi

  step "Updating files and images"
  download_files
  if [ "$RUNTIME" = "quadlet" ]; then
    render_quadlet_units
  else
    old="$(get_env AVALOK_VERSION "$envf")"
    if [ "$old" != "$IMAGE_TAG" ]; then
      set_env AVALOK_VERSION "$IMAGE_TAG" "$envf"
      ok "AVALOK_VERSION: ${old:-latest} -> $IMAGE_TAG (only this line of $(basename "$envf") changed)"
    fi
  fi
  PUBLIC_URL="$(get_env AVALOK_PUBLIC_URL "$envf")"
  start_stack || diagnose

  step "Waiting for Avalok to become healthy"
  wait_healthy || diagnose
  printf '\n%s%s  Upgraded to %s.%s\n\n' "$GREEN" "$BOLD" "$IMAGE_TAG" "$NC"
}

do_reset_only() {
  TOTAL_STEPS=3
  step "Checking the existing install"
  require_existing
  step "Resetting the database"
  do_reset_db
  IMAGE_TAG="$(get_env AVALOK_VERSION "$(env_file_path)")"; IMAGE_TAG="${IMAGE_TAG:-latest}"
  if [ "$RUNTIME" = "quadlet" ]; then
    IMAGE_TAG="$(sed -n 's/^Image=ghcr\.io\/avalokhq\/avalok://p' "$QUADLET_DIR/avalok.container" 2>/dev/null | head -n 1)"
  fi
  start_stack || diagnose
  step "Waiting for Avalok to become healthy"
  wait_healthy || diagnose
  PUBLIC_URL="$(get_env AVALOK_PUBLIC_URL "$(env_file_path)")"
  print_success
}

do_uninstall() {
  TOTAL_STEPS=2
  step "Checking the existing install"
  require_existing
  ok "Found $(runtime_label) install in $INSTALL_DIR"

  step "Removing"
  if [ "$PURGE" = 1 ]; then
    printf '\n  %s%s--purge DELETES the database volume and %s (including the encryption key).%s\n' "$RED" "$BOLD" "$INSTALL_DIR" "$NC"
    if [ "$INTERACTIVE" = 1 ]; then
      local reply
      printf '  Type %sdelete%s to confirm: ' "$BOLD" "$NC" >/dev/tty
      IFS= read -r reply </dev/tty || reply=""
      [ "$reply" = "delete" ] || die "Cancelled; nothing was removed."
    else
      warn "--purge with --non-interactive: proceeding without a prompt."
    fi
    local keep="$HOME/avalok-final-backup-$TS"
    mkdir -p "$keep" && chmod 700 "$keep"
    cp -p "$(env_file_path)" "$keep/" 2>/dev/null
    if dump_db "$keep/avalok-db.sql"; then :; else warn "No database dump taken (database not running or external)."; fi
    info "Last-chance backup kept in $keep (delete it when you are sure)"
  fi

  if [ "$RUNTIME" = "quadlet" ]; then
    "${SYSTEMCTL[@]}" stop avalok.service avalok-postgres.service avalok-pod.service >/dev/null 2>&1
    local f
    for f in avalok.pod avalok.container avalok-postgres.container avalok-pgdata.volume; do
      [ -f "$QUADLET_DIR/$f" ] && rm -f "$QUADLET_DIR/$f"
    done
    "${SYSTEMCTL[@]}" daemon-reload
    podman pod rm -f avalok >/dev/null 2>&1
    ok "Stopped Avalok and removed its systemd units"
    if [ "$PURGE" = 1 ]; then
      podman volume rm -f avalok-pgdata >/dev/null 2>&1 && ok "Deleted volume avalok-pgdata"
    fi
  else
    if [ "$PURGE" = 1 ]; then
      compose down -v --remove-orphans && ok "Removed containers, network and volumes"
    else
      compose down --remove-orphans && ok "Removed containers and network (data volume kept)"
    fi
  fi

  if [ "$PURGE" = 1 ]; then
    rm -rf "$INSTALL_DIR" && ok "Deleted $INSTALL_DIR"
    printf '\n  Avalok was removed completely.\n\n'
  else
    printf '\n  Avalok was stopped and removed. Your data volume and %s are kept.\n' "$(env_file_path)"
    printf '  Reinstall later with the same --dir to pick everything up again, or delete it all with --uninstall --purge.\n\n'
  fi
}

# --- Main -----------------------------------------------------------------------------------
print_banner
case "$ACTION" in
  install)
    if [ "$RESET_DB" = 1 ] && [ -f "${INSTALL_DIR:-$(default_dir)}/.install-state" ]; then
      do_reset_only
    else
      do_install
    fi ;;
  upgrade)   do_upgrade ;;
  uninstall) do_uninstall ;;
esac
