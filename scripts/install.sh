#!/usr/bin/env sh
# Install a reify release binary.
#
#   curl -fsSL https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.sh | sh
#
# Windows uses scripts/install.ps1.
#
# Environment:
#   REIFY_VERSION       version tag, for example v0.2.0 (default: latest)
#   REIFY_REPO          GitHub owner/repo (default: yaklang/reify)
#   REIFY_INSTALL_DIR   target directory (default: ~/.local/bin)
#   REIFY_BASE_URL      override the download base (used by tests)
set -eu

REPO=${REIFY_REPO:-yaklang/reify}
VERSION=${REIFY_VERSION:-latest}
INSTALL_DIR=${REIFY_INSTALL_DIR:-"$HOME/.local/bin"}
BASE=${REIFY_BASE_URL:-https://github.com/$REPO/releases/download}
BASE=${BASE%/}

say() { printf '%s\n' "$*"; }
die() { printf 'reify install: %s\n' "$*" >&2; exit 1; }

need() {
	command -v "$1" >/dev/null 2>&1 || die "missing required command: $1"
}

need uname
need tar
need curl

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
	linux) os=linux ;;
	darwin) os=darwin ;;
	mingw*|msys*|cygwin*)
		die 'Windows detected; run scripts/install.ps1 in PowerShell: powershell -ExecutionPolicy Bypass -c "irm https://raw.githubusercontent.com/yaklang/reify/main/scripts/install.ps1 | iex"'
		;;
	*) die "unsupported operating system: $os (Windows: use scripts/install.ps1)" ;;
esac

arch=$(uname -m)
case "$arch" in
	x86_64|amd64) arch=amd64 ;;
	arm64|aarch64) arch=arm64 ;;
	*) die "unsupported architecture: $arch" ;;
esac

if [ "$VERSION" = "latest" ]; then
	api="https://api.github.com/repos/$REPO/releases/latest"
	VERSION=$(curl -fsSL "$api" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
	[ -n "$VERSION" ] || die "cannot resolve the latest release; set REIFY_VERSION"
fi

case "$VERSION" in
	v*) tag=$VERSION ;;
	*) tag="v$VERSION" ;;
esac

asset="reify-$os-$arch.tar.gz"
url="$BASE/$tag/$asset"
sums_url="$BASE/$tag/sha256sums.txt"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/reify-install.XXXXXX") || die "cannot create a temporary directory"
say "downloading $url"
curl -fsSL "$url" -o "$tmp/$asset" || die "download failed: $url"
curl -fsSL "$sums_url" -o "$tmp/sha256sums.txt" || die "download failed: $sums_url"

expected=$(awk -v name="$asset" '$2==name || $2=="*"name {print $1}' "$tmp/sha256sums.txt")
[ -n "$expected" ] || die "no checksum for $asset in sha256sums.txt"

if command -v sha256sum >/dev/null 2>&1; then
	actual=$(sha256sum "$tmp/$asset" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
	actual=$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')
else
	die "missing sha256sum or shasum"
fi
[ "$actual" = "$expected" ] || die "checksum mismatch: got $actual want $expected"
say "checksum ok: $expected"

tar -xzf "$tmp/$asset" -C "$tmp" || die "cannot extract $asset"
binary=$(find "$tmp" -type f \( -name reify -o -name "reify-$os-$arch" -o -name "reify-$os-$arch.exe" \) -perm -u+x | head -n 1)
[ -n "$binary" ] || die "archive does not contain a reify binary"

mkdir -p "$INSTALL_DIR" || die "cannot create $INSTALL_DIR"
target="$INSTALL_DIR/reify"
cp "$binary" "$target" || die "cannot write $target"
chmod 0755 "$target"

say "installed $target"
"$target" version
say "add $INSTALL_DIR to PATH if it is not there yet"
