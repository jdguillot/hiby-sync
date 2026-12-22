#!/usr/bin/env bash
# Serve the UI with a fake backend for design work: http://localhost:8765/
# Scenarios: ?unplugged ?fresh ?nochanges ?blocked ?fail ?nospace ?noremove
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -r frontend/dist/. "$tmp"/
cp frontend/dev/dev-mock.js "$tmp"/
echo "UI preview on http://localhost:${PORT:-8765}/"
python3 -m http.server "${PORT:-8765}" --bind 127.0.0.1 --directory "$tmp"
