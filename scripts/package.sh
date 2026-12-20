#!/usr/bin/env bash
set -euo pipefail

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
version=${1:-v0.1.0}
[[ "$version" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$ ]] || {
  printf 'error: version must look like vX.Y.Z (got %s)\n' "$version" >&2
  exit 1
}

cli_version=${version#v}
out_dir="$repo_root/dist"
rm -rf "$out_dir"
mkdir -p "$out_dir"

if command -v sha256sum >/dev/null 2>&1; then
  hash_cmd() { sha256sum "$@"; }
elif command -v shasum >/dev/null 2>&1; then
  hash_cmd() { shasum -a 256 "$@"; }
else
  printf 'error: sha256sum or shasum is required\n' >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

targets=(
  "darwin arm64"
  "darwin amd64"
  "linux arm64"
  "linux amd64"
)

archives=()
for pair in "${targets[@]}"; do
  read -r goos goarch <<< "$pair"
  bundle="browserctl_${version}_${goos}_${goarch}"
  stage="$work/$bundle"
  mkdir -p "$stage"

  printf 'Building %s/%s (%s)...\n' "$goos" "$goarch" "$version"
  (
    cd "$repo_root"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
      go build -trimpath \
      -ldflags="-s -w -X github.com/Xichun123/browserctl/internal/contract.CLIVersion=${cli_version}" \
      -o "$stage/browserctl" ./cmd/browserctl
  )
  chmod 755 "$stage/browserctl"
  cp -R "$repo_root/extension" "$stage/extension"
  find "$stage/extension" -name '.DS_Store' -delete
  cp "$repo_root/LICENSE" "$stage/LICENSE"
  cp "$repo_root/README.md" "$stage/README.md"

  archive="${bundle}.tar.gz"
  COPYFILE_DISABLE=1 tar -czf "$out_dir/$archive" -C "$work" "$bundle"
  archives+=("$archive")
done

install -m 0755 "$repo_root/scripts/install.sh" "$out_dir/install.sh"
(
  cd "$out_dir"
  hash_cmd "${archives[@]}" install.sh > checksums.txt
)

printf 'Packaged %s into %s:\n' "$version" "$out_dir"
ls -lh "$out_dir"
