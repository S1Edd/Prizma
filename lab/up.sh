#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
SPM="$ROOT/../spm/secure-proxy-manager"
TLS="$ROOT/state/caldera-tls"
PROXY_TLS="$ROOT/state/proxy-tls"

for tool in docker rsync openssl git; do
  command -v "$tool" >/dev/null 2>&1 || { echo "Missing required command: $tool" >&2; exit 1; }
done
docker compose version >/dev/null

# Keep SPM as the sibling source tree. Fresh installations start from a pinned
# upstream revision and apply only the source changes shipped with this lab.
if [ ! -d "$SPM" ]; then
  mkdir -p "$(dirname "$SPM")"
  git clone https://github.com/fabriziosalmi/secure-proxy-manager.git "$SPM"
  git -C "$SPM" checkout --detach c800bc5
fi
test -f "$SPM/proxy/Dockerfile" || { echo "Missing SPM sources in $SPM" >&2; exit 1; }
test -f "$SPM/ui/Dockerfile" || { echo "Missing SPM UI sources in $SPM/ui" >&2; exit 1; }
if [ ! -f "$SPM/waf-go/capture.go" ] || [ ! -f "$SPM/backend-go/internal/handlers/http_capture.go" ]; then
  git -C "$SPM" apply --check "$ROOT/lab/spm-capture.patch" || {
    echo "Existing SPM differs from the lab base; keep your changes and inspect the patch" >&2
    exit 1
  }
  git -C "$SPM" apply "$ROOT/lab/spm-capture.patch"
  echo "Applied the lab's SPM HTTP capture patch"
fi
sh "$ROOT/lab/ensure-proxy-tls.sh" "$PROXY_TLS"

# Generate only missing local lab state. Existing credentials and certificates stay intact.
if [ ! -f "$SPM/.env" ]; then
  umask 077
  printf 'BASIC_AUTH_USERNAME=admin\nBASIC_AUTH_PASSWORD=%s\n' "$(openssl rand -hex 16)" > "$SPM/.env"
  echo "Created SPM credentials in $SPM/.env"
fi
mkdir -p "$TLS"
if [ ! -f "$TLS/server.crt" ] || [ ! -f "$TLS/server.key" ]; then
  umask 077
  openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
    -keyout "$TLS/server.key" -out "$TLS/server.crt" \
    -subj '/CN=caldera-web.test' \
    -addext 'subjectAltName=DNS:caldera-web.test,IP:127.0.0.1' >/dev/null 2>&1
  chmod 644 "$TLS/server.crt"
  echo "Created local CALDERA TLS certificate"
fi
cat "$TLS/server.crt" "$PROXY_TLS/ca.crt" > "$PROXY_TLS/ca-bundle.crt"
chmod 644 "$PROXY_TLS/ca-bundle.crt"

"$ROOT/lab/prepare.sh"
cd "$ROOT"
docker compose -f lab.compose.yml config --quiet
if ! docker image inspect prizma-caldera:web >/dev/null 2>&1; then
  docker build --build-arg VARIANT=slim -f lab/caldera-context/Dockerfile \
    -t prizma-caldera:web lab/caldera-context
fi
docker compose -f lab.compose.yml up -d --build

# A running container is not necessarily a ready web server.
tries=0
until docker compose -f lab.compose.yml exec -T proxy \
  curl --silent --show-error --fail --max-time 3 --output /dev/null \
  http://caldera-web.test:80/ >/dev/null 2>&1; do
  tries=$((tries + 1))
  if [ "$tries" -ge 30 ]; then
    echo "CALDERA did not become ready; inspect: docker compose -f lab.compose.yml logs caldera" >&2
    exit 1
  fi
  sleep 2
done
docker compose -f lab.compose.yml ps
echo "Sandcat container is idle; the agent is not started automatically."
