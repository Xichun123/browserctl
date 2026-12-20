#!/usr/bin/env bash
# Installs the browserctl binary and its companion Chrome MV3 extension.
# Never installs Agent Skills or modifies shell RC files.
set -euo pipefail

fail() { printf 'error: %s\n' "$*" >&2; exit 1; }

version='latest'
from_dir=''
run_setup=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --from-dir)
      [[ $# -ge 2 ]] || fail '--from-dir requires a directory path'
      from_dir=$2
      shift 2
      ;;
    --setup)
      run_setup=1
      shift
      ;;
    -h|--help)
      cat <<'EOF'
Usage: install.sh [latest|vX.Y.Z] [--from-dir DIR] [--setup]

Options:
  latest|vX.Y.Z     Release tag to install (default: latest)
  --from-dir DIR    Install from a local dist/ directory containing tarballs and checksums.txt
  --setup           Run `browserctl setup` immediately after installation

Environment:
  BROWSERCTL_INSTALL_DIR  Binary install directory (default: ~/.local/bin)
  BROWSERCTL_DATA_DIR     Extension & data directory (default: ~/.local/share/browserctl)
  BROWSERCTL_REPO         GitHub owner/repo (default: Xichun123/browserctl)
EOF
      exit 0
      ;;
    -*)
      fail "unknown option: $1"
      ;;
    *)
      [[ "$version" = 'latest' ]] || fail 'usage: bash install.sh [latest|vX.Y.Z] [--from-dir DIR] [--setup]'
      version=$1
      shift
      ;;
  esac
done

if [[ -n "$from_dir" ]]; then
  [[ "$version" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$ ]] || \
    fail 'with --from-dir, specify an explicit version like v0.1.0'
else
  [[ "$version" = latest || "$version" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || \
    fail 'version must be latest or vX.Y.Z'
fi

case "$(uname -s)" in
  Darwin) os=darwin;;
  Linux) os=linux;;
  *) fail 'supported systems: macOS and Linux';;
esac

case "$(uname -m)" in
  arm64|aarch64) arch=arm64;;
  x86_64|amd64) arch=amd64;;
  *) fail 'supported architectures: arm64 and amd64';;
esac

command -v tar >/dev/null || fail 'tar is required'
if command -v sha256sum >/dev/null; then
  hash_file() { sha256sum "$1"; }
elif command -v shasum >/dev/null; then
  hash_file() { shasum -a 256 "$1"; }
else
  fail 'sha256sum or shasum is required'
fi

install_dir=${BROWSERCTL_INSTALL_DIR:-"$HOME/.local/bin"}
data_dir=${BROWSERCTL_DATA_DIR:-"$HOME/.local/share/browserctl"}
repo=${BROWSERCTL_REPO:-"Xichun123/browserctl"}
[[ "$install_dir" = /* ]] || fail 'BROWSERCTL_INSTALL_DIR must be absolute'
[[ "$data_dir" = /* ]] || fail 'BROWSERCTL_DATA_DIR must be absolute'
[[ "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || fail 'invalid BROWSERCTL_REPO'

base="https://github.com/${repo}/releases"
fetch() {
  curl --fail --silent --show-error --location \
    --proto '=https' --proto-redir '=https' \
    --connect-timeout 15 --max-time 300 "$@"
}

if [[ -z "$from_dir" ]]; then
  command -v curl >/dev/null || fail 'curl is required'
  if [[ "$version" = latest ]]; then
    # Resolve once so a concurrent release cannot mix archive and checksum versions.
    resolved=$(fetch --output /dev/null --write-out '%{url_effective}' "$base/latest")
    resolved=${resolved%%\?*}
    resolved=${resolved%/}
    [[ "$resolved" = "$base/tag/"* ]] || fail 'cannot resolve latest release'
    version=${resolved#"$base/tag/"}
    [[ "$version" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail 'latest release has an unsupported tag'
  fi
fi

bundle="browserctl_${version}_${os}_${arch}"
asset="${bundle}.tar.gz"
work=$(mktemp -d)
staged_bin=''
staged_ext=''
backup_ext=''

cleanup() {
  rm -rf -- "$work"
  if [[ -n "$staged_bin" ]]; then rm -f -- "$staged_bin"; fi
  if [[ -n "$staged_ext" ]]; then rm -rf -- "$staged_ext"; fi
  if [[ -n "$backup_ext" && -d "$backup_ext" && ! -e "$data_dir/extension" ]]; then
    mv -- "$backup_ext" "$data_dir/extension" || true
  elif [[ -n "$backup_ext" ]]; then
    rm -rf -- "$backup_ext"
  fi
}
trap cleanup EXIT
trap 'exit 130' HUP INT TERM

if [[ -n "$from_dir" ]]; then
  [[ -f "$from_dir/$asset" ]] || fail "missing local archive: $from_dir/$asset"
  [[ -f "$from_dir/checksums.txt" ]] || fail "missing local checksums: $from_dir/checksums.txt"
  cp -- "$from_dir/$asset" "$work/$asset"
  cp -- "$from_dir/checksums.txt" "$work/checksums.txt"
else
  url="$base/download/$version"
  fetch --output "$work/$asset" "$url/$asset"
  fetch --output "$work/checksums.txt" "$url/checksums.txt"
fi

expected=$(awk -v name="$asset" '$2 == name {print $1; n++} END {if (n != 1) exit 1}' "$work/checksums.txt") || \
  fail 'missing or duplicate checksum'
[[ "$expected" =~ ^[0-9a-f]{64}$ ]] || fail 'invalid SHA-256 checksum'
actual=$(hash_file "$work/$asset")
[[ "${actual%% *}" = "$expected" ]] || fail 'SHA-256 mismatch; existing installation was not changed'

tar -xzf "$work/$asset" -C "$work"
[[ -f "$work/$bundle/browserctl" ]] || fail 'archive is missing browserctl binary'
[[ -f "$work/$bundle/extension/manifest.json" ]] || fail 'archive is missing extension/manifest.json'

mkdir -p -- "$install_dir" "$data_dir"
chmod 700 "$data_dir"
target="$install_dir/browserctl"
ext_target="$data_dir/extension"

[[ ! -d "$target" ]] || fail 'binary destination is a directory'
[[ ! -L "$ext_target" && ( ! -e "$ext_target" || -d "$ext_target" ) ]] || \
  fail 'extension destination must be a directory, not a file or symlink'

# Stage binary on the destination filesystem for atomic replacement.
staged_bin=$(mktemp "$install_dir/.browserctl-install.XXXXXXXX")
cp -- "$work/$bundle/browserctl" "$staged_bin"
chmod 755 "$staged_bin"

# Stage extension directory on the destination filesystem for clean swap.
staged_ext=$(mktemp -d "$data_dir/.extension-install.XXXXXXXX")
cp -R -- "$work/$bundle/extension/." "$staged_ext/"
chmod 755 "$staged_ext"

if [[ -d "$ext_target" ]]; then
  backup_ext="$data_dir/.extension-prev.$$"
  rm -rf -- "$backup_ext"
  mv -- "$ext_target" "$backup_ext"
fi
mv -- "$staged_ext" "$ext_target"
staged_ext=''

if [[ "$os" = linux ]]; then
  mv -fT -- "$staged_bin" "$target"
else
  [[ ! -d "$target" ]] || fail 'binary destination became a directory'
  mv -fh -- "$staged_bin" "$target"
fi
staged_bin=''

if [[ -n "$backup_ext" ]]; then
  rm -rf -- "$backup_ext"
  backup_ext=''
fi

printf 'Installed browserctl %s\n' "$version"
printf '  Binary:    %s\n' "$target"
printf '  Extension: %s\n' "$ext_target"

if [[ "$run_setup" -eq 1 ]]; then
  BROWSERCTL_DATA_DIR="$data_dir" "$target" setup
else
  printf '\nNext steps:\n'
  printf '  1. Ensure %s is in your PATH.\n' "$install_dir"
  printf '  2. Run: %s setup\n' "$target"
  printf '  3. Load unpacked Chrome extension from: %s\n' "$ext_target"
  printf '  4. Verify with: browserctl doctor\n'
  printf '\nSkill installation is separate; no Skill or shell configuration was changed.\n'
fi
