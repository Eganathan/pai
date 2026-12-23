#!/bin/bash
# Installs the latest released pai, checking it against the release's checksums.
# PAI_BIN chooses the folder (default: ~/.local/bin).
set -euo pipefail
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in darwin | linux) ;; *) echo "pai runs on macOS and Linux" >&2; exit 1 ;; esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "unsupported processor: $(uname -m)" >&2; exit 1 ;;
esac
file="pai-$os-$arch.tar.gz"
base="https://github.com/Eganathan/pai/releases/latest/download"
dir="${PAI_BIN:-$HOME/.local/bin}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/$file" "$base/$file"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"
sum="sha256sum"
command -v sha256sum >/dev/null || sum="shasum -a 256"
(cd "$tmp" && grep " $file\$" checksums.txt | $sum -c - >/dev/null)
tar -xzf "$tmp/$file" -C "$tmp"
mkdir -p "$dir"
install -m 0755 "$tmp/pai" "$dir/pai"
echo "installed $("$dir/pai" version) in $dir"
case ":$PATH:" in *":$dir:"*) ;; *) echo "add $dir to your PATH" ;; esac
