#!/usr/bin/env bash
set -e
cd "$(dirname "$0")"
if [ ! -x ./chaoxing ] || [ -n "$(find . -path ./.git -prune -o -path ./.venv -prune -o -type f \( -name '*.go' -o -path './web/*' \) -newer ./chaoxing -print -quit 2>/dev/null)" ]; then
  go build -o chaoxing .
fi
exec ./chaoxing
