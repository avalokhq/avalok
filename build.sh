#!/bin/bash
# Builds the Avalok server and agent into bin/.
#
#   ./build.sh            web UI + bin/avalok (linux/amd64), bin/avalok-agent (linux/amd64),
#                         bin/avalok-agent.exe (windows/amd64)
#   ./build.sh --image    the above, then the container image avalok:dev
#   VERSION=2.0.0 ./build.sh
set -e

VERSION="${VERSION:-dev}"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
REQUIRED_NODE_MAJOR=22
REQUIRED_GO_MAJOR=1
REQUIRED_GO_MINOR=26

BUILD_IMAGE=false
for arg in "$@"; do
    case "$arg" in
        --image) BUILD_IMAGE=true ;;
        -h|--help)
            sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'
            exit 0
            ;;
        *) echo "Unknown option: $arg (use --image or --help)"; exit 1 ;;
    esac
done

TOTAL_STEPS=5
$BUILD_IMAGE && TOTAL_STEPS=6

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

info()  { echo -e "${GREEN}[✓]${NC} $1"; }
warn()  { echo -e "${YELLOW}[!]${NC} $1"; }
fail()  { echo -e "${RED}[✗]${NC} $1"; exit 1; }

cd "$(dirname "$0")"

echo "=== Avalok Build ==="
echo "    version ${VERSION}, commit ${COMMIT}"
echo ""

# ---------------------------------------------------------------------------
# 1. Check Go
# ---------------------------------------------------------------------------
echo "[1/${TOTAL_STEPS}] Checking Go..."

if ! command -v go &>/dev/null; then
    fail "Go is not installed. Install Go ${REQUIRED_GO_MAJOR}.${REQUIRED_GO_MINOR}+ from https://go.dev/dl/"
fi

GO_VERSION=$(go version | grep -oE '[0-9]+\.[0-9]+' | head -1)
GO_MAJOR=$(echo "$GO_VERSION" | cut -d. -f1)
GO_MINOR=$(echo "$GO_VERSION" | cut -d. -f2)

if [ "$GO_MAJOR" -lt "$REQUIRED_GO_MAJOR" ] || { [ "$GO_MAJOR" -eq "$REQUIRED_GO_MAJOR" ] && [ "$GO_MINOR" -lt "$REQUIRED_GO_MINOR" ]; }; then
    fail "Go ${GO_VERSION} found, but ${REQUIRED_GO_MAJOR}.${REQUIRED_GO_MINOR}+ is required. Update from https://go.dev/dl/"
fi
info "Go ${GO_VERSION} — OK"

# ---------------------------------------------------------------------------
# 2. Check Node.js (handle nvm, fnm, system node)
# ---------------------------------------------------------------------------
echo ""
echo "[2/${TOTAL_STEPS}] Checking Node.js..."

load_nvm() {
    export NVM_DIR="${NVM_DIR:-$HOME/.nvm}"
    if [ -s "$NVM_DIR/nvm.sh" ]; then
        # shellcheck source=/dev/null
        source "$NVM_DIR/nvm.sh"
        return 0
    fi
    # Windows: nvm-windows doesn't use nvm.sh — check if nvm command exists
    if command -v nvm &>/dev/null; then
        return 0
    fi
    return 1
}

HAS_NVM=false
HAS_FNM=false
NODE_OK=false

if load_nvm; then
    HAS_NVM=true
elif command -v fnm &>/dev/null; then
    HAS_FNM=true
fi

ensure_node_version() {
    if ! command -v node &>/dev/null; then
        return 1
    fi
    local NODE_VERSION
    NODE_VERSION=$(node -v | grep -oE '[0-9]+' | head -1)
    if [ "$NODE_VERSION" -ge "$REQUIRED_NODE_MAJOR" ]; then
        return 0
    fi
    return 1
}

if ensure_node_version; then
    NODE_OK=true
    info "Node $(node -v) — OK"
elif $HAS_NVM; then
    warn "Node ${REQUIRED_NODE_MAJOR}+ not active. Attempting to switch via nvm..."
    if nvm use "$REQUIRED_NODE_MAJOR" 2>/dev/null; then
        info "Switched to Node $(node -v) via nvm"
        NODE_OK=true
    elif nvm install "$REQUIRED_NODE_MAJOR" 2>/dev/null; then
        nvm use "$REQUIRED_NODE_MAJOR"
        info "Installed and switched to Node $(node -v) via nvm"
        NODE_OK=true
    fi
elif $HAS_FNM; then
    warn "Node ${REQUIRED_NODE_MAJOR}+ not active. Attempting to switch via fnm..."
    if fnm use "$REQUIRED_NODE_MAJOR" 2>/dev/null; then
        eval "$(fnm env)"
        info "Switched to Node $(node -v) via fnm"
        NODE_OK=true
    elif fnm install "$REQUIRED_NODE_MAJOR" 2>/dev/null; then
        fnm use "$REQUIRED_NODE_MAJOR"
        eval "$(fnm env)"
        info "Installed and switched to Node $(node -v) via fnm"
        NODE_OK=true
    fi
fi

if ! $NODE_OK; then
    if command -v node &>/dev/null; then
        CURRENT_NODE=$(node -v)
        fail "Node ${CURRENT_NODE} found, but ${REQUIRED_NODE_MAJOR}+ is required. Run: nvm install ${REQUIRED_NODE_MAJOR}"
    else
        fail "Node.js is not installed. Install Node ${REQUIRED_NODE_MAJOR}+ from https://nodejs.org/ or via nvm/fnm."
    fi
fi

if ! command -v npm &>/dev/null; then
    fail "npm not found. It should come with Node.js — check your installation."
fi

# ---------------------------------------------------------------------------
# 3. Install frontend dependencies
# ---------------------------------------------------------------------------
echo ""
echo "[3/${TOTAL_STEPS}] Installing frontend dependencies..."

cd web

if [ -f "node_modules/.package-lock.json" ] && [ "package-lock.json" -ot "node_modules/.package-lock.json" ]; then
    info "node_modules up to date — skipping install"
else
    if [ -f "package-lock.json" ]; then
        npm ci --loglevel=error
    else
        warn "No package-lock.json found — running npm install (this will create one)"
        npm install --loglevel=error
    fi
    info "Dependencies installed"
fi

cd ..

# ---------------------------------------------------------------------------
# 4. Build frontend + copy to embed directory
# ---------------------------------------------------------------------------
echo ""
echo "[4/${TOTAL_STEPS}] Building frontend..."

(cd web && npm run build)

WEBUI_DIST=internal/webui/dist
mkdir -p "$WEBUI_DIST"
# Remove the previous build but keep .gitkeep (the directory must exist for go:embed).
find "$WEBUI_DIST" -mindepth 1 ! -name .gitkeep -exec rm -rf {} + 2>/dev/null || true
cp -r web/dist/. "$WEBUI_DIST/"
touch "$WEBUI_DIST/.gitkeep"

info "Frontend built and copied to ${WEBUI_DIST}/"

# ---------------------------------------------------------------------------
# 5. Build Go binaries
# ---------------------------------------------------------------------------
echo ""
echo "[5/${TOTAL_STEPS}] Building Go binaries..."

go mod tidy

mkdir -p bin

LDFLAGS="-s -w \
-X github.com/avalokhq/avalok/internal/version.Version=${VERSION} \
-X github.com/avalokhq/avalok/internal/version.Commit=${COMMIT} \
-X github.com/avalokhq/avalok/internal/version.BuildDate=${BUILD_DATE}"

echo "  → avalok (Linux amd64)..."
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o bin/avalok ./cmd/avalok
info "bin/avalok"

echo "  → avalok-agent (Linux amd64)..."
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o bin/avalok-agent ./cmd/avalok-agent
info "bin/avalok-agent"

echo "  → avalok-agent (Windows amd64)..."
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o bin/avalok-agent.exe ./cmd/avalok-agent
info "bin/avalok-agent.exe"

# ---------------------------------------------------------------------------
# 6. Container image (optional)
# ---------------------------------------------------------------------------
if $BUILD_IMAGE; then
    echo ""
    echo "[6/${TOTAL_STEPS}] Building container image avalok:dev..."
    if ! command -v docker &>/dev/null; then
        fail "docker not found. Install Docker (or alias podman as docker) to use --image."
    fi
    docker build -t avalok:dev \
        --build-arg VERSION="$VERSION" \
        --build-arg COMMIT="$COMMIT" \
        --build-arg BUILD_DATE="$BUILD_DATE" \
        .
    info "Image avalok:dev"
fi

echo ""
echo "=== Build complete ==="
echo ""
ls -lh bin/avalok bin/avalok-agent bin/avalok-agent.exe
