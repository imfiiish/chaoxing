#!/usr/bin/env bash
set -e
cd "$(dirname "$0")"
if [ ! -x ./chaoxing ] || [ -n "$(find . -name '*.go' -newer ./chaoxing -print -quit 2>/dev/null)" ]; then
  go build -o chaoxing .
fi
exec ./chaoxing
