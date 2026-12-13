#!/bin/sh
set -eu

DEST=${1:?Usage: ensure-proxy-tls.sh DIRECTORY}
mkdir -p "$DEST"
if [ -s "$DEST/leaf.crt" ] && [ -s "$DEST/leaf.key" ] && [ -s "$DEST/ca.crt" ]; then
  exit 0
fi

# Local lab material only. Squid uses this certificate for its TLS listener.
umask 077
TMP="$DEST/.tls-$$"
trap 'rm -f "$TMP.key" "$TMP.crt"' EXIT HUP INT TERM
openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
  -keyout "$TMP.key" -out "$TMP.crt" \
  -subj '/CN=collector.test' \
  -addext 'basicConstraints=critical,CA:TRUE' \
  -addext 'keyUsage=critical,digitalSignature,keyCertSign,cRLSign' >/dev/null 2>&1
mv "$TMP.key" "$DEST/leaf.key"
mv "$TMP.crt" "$DEST/leaf.crt"
cp "$DEST/leaf.crt" "$DEST/ca.crt"
chmod 644 "$DEST/leaf.crt" "$DEST/ca.crt"
echo "Created local Squid TLS certificate in $DEST"
