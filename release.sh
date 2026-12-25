#!/bin/bash
# Publish the committed Железяка release (signed Git tag), built with the durable Go toolchain.
# Needs the signing key in ~/.config/zhelezyaka/release.ed25519 (never in the repo).
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")"
export PATH=$HOME/.local/go-toolchain/bin:$PATH GOPATH=${GOPATH:-$HOME/.cache/go-botti}
exec python3 publish.py
