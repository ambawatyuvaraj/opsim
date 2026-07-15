#!/usr/bin/env sh
# opsim installer for any Linux machine (MASTER_SPEC ADR-011).
# Usage:   git clone <repo> && cd opsim && ./install.sh
# Installs the `opsim` launcher to ~/.local/bin and pre-builds the images.
set -eu

ROOT=$(cd "$(dirname "$0")" && pwd)
BIN="$HOME/.local/bin"

command -v docker >/dev/null 2>&1 || {
  echo "docker is required. Install Docker Engine first: https://docs.docker.com/engine/install/" >&2
  exit 1
}
docker compose version >/dev/null 2>&1 || {
  echo "docker compose v2 is required (ships with modern Docker)." >&2
  exit 1
}

mkdir -p "$BIN"
ln -sf "$ROOT/bin/opsim" "$BIN/opsim"
chmod +x "$ROOT/bin/opsim"

case ":$PATH:" in
  *":$BIN:"*) ;;
  *) echo "NOTE: add $BIN to your PATH (e.g. echo 'export PATH=\$PATH:$BIN' >> ~/.bashrc)" ;;
esac

echo "installed: $BIN/opsim"
echo "start the simulator with:  opsim up"
