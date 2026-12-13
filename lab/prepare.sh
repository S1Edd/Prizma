#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
DEST="$ROOT/lab/caldera-context"
mkdir -p "$DEST" "$ROOT/lab/spm-web-context/ui"
rsync -a --delete \
  --exclude '.git/' --exclude '.git-backup/' --exclude '.calderavenv/' --exclude 'node_modules/' \
  --exclude '__pycache__/' --exclude '*.pyc' --exclude 'atomic-red-team/' \
  --exclude '*_store' --exclude 'backup/' --exclude 'ftp_dir/' \
  "$ROOT/caldera/" "$DEST/"
cat > "$DEST/.dockerignore" <<'EOF'
.git/
.git-backup/
.calderavenv/
**/node_modules/
**/__pycache__/
**/*.pyc
EOF
SPM_UI="$ROOT/spm/secure-proxy-manager/ui"
rsync -a --delete --exclude 'node_modules/' --exclude 'dist/' \
  "$SPM_UI/" "$ROOT/lab/spm-web-context/ui/"
cp "$SPM_UI/Dockerfile" "$ROOT/lab/Dockerfile.spm-web"
# The lab Squid configuration is mounted by Compose at runtime.
