#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
"$ROOT/lab/prepare.sh"
cd "$ROOT"
if ! docker image inspect prizma-caldera:web >/dev/null 2>&1; then
  docker build --build-arg VARIANT=slim -f lab/caldera-context/Dockerfile \
    -t prizma-caldera:web lab/caldera-context
fi
docker compose -f lab.compose.yml up -d --build
docker compose -f lab.compose.yml ps
