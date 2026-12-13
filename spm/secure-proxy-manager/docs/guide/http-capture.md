# HTTP capture

Open **Traffic → Access logs** (https://localhost:8443/logs), select a request,
and view HTTP headers and bodies in its existing Request details panel.
The existing administrator login is required. The former /http-traffic URL
redirects to /logs; there is no separate HTTP traffic navigation item.
Only access-log entries carrying an ICAP capture ID can show captured content.
Older entries without that ID remain readable and explicitly say no content was
captured. Bodies are never attached by guessing from URL or timestamp.

The WAF records HTTP messages received over ICAP, including allowed messages,
requests bypassing WAF inspection for LAN hosts, and upstream responses later
blocked by the WAF. A generated WAF response is a separate third part. Headers
retain repeated values; Host and transfer metadata parsed separately by Go are
included. URL query parameters are retained. Header names/spacing are normalized
by the HTTP parser; this is a capture of HTTP content, not a packet capture.

Squid sends its master transaction ID in the ICAP-only X-SPM-Transaction header.
The WAF maps this to a random capture ID. It does not add a tracking header to
the HTTP request sent upstream. Missing correlations are displayed as separate
records; URL/time matching is never used.

## Storage and limits

Body files use a dedicated http-capture Docker volume shared by WAF and backend.
The WAF cannot access the backend database or signing keys. Only metadata is
delivered through the bounded asynchronous queue using the existing service
credential. This credential cannot read the capture API.

| Environment variable | Default | Meaning |
| --- | --- | --- |
| HTTP_CAPTURE_ENABLED | 1 | Set 0 on WAF to stop capture |
| HTTP_CAPTURE_MAX_BODY_BYTES | 67108864 | Maximum saved bytes per body (64 MiB) |
| HTTP_CAPTURE_RETENTION_DAYS | 7 | Retention on backend |
| HTTP_CAPTURE_QUOTA_BYTES | 1073741824 | Body-file quota on backend (1 GiB) |

Compose passes these variables from .env. Recreate the affected containers after
changing them. The backend sweeps retention/quota once per minute, keeps at most
10,000 exchanges, and removes orphaned files after one hour. The quota is a
retention target, not a filesystem reservation: concurrent writes and the grace
period may temporarily exceed it. Capture errors do not block ordinary traffic.

Bodies larger than the configured limit are saved as a prefix and marked
incomplete. The entire original body is still passed to the WAF/proxy. The WAF
spools up to the limit before inspection, so capture adds disk I/O and latency.
Streaming responses are therefore unsuitable for unlimited capture.

The GUI preview is limited to 256 KiB of decoded data. Gzip and deflate are
decoded for viewing only; downloads always contain the original saved bytes.
Other encodings and binary data can be viewed as HEX and downloaded. A downloaded
incomplete body is still only a prefix, including for compressed bodies.

Captured headers and bodies can contain credentials and personal data. They are
available to the project's existing administrator accounts. The feature
intentionally records full values for this laboratory; ordinary access-log
redaction does not redact these body files.

## Coverage

- HTTPS content requires Squid SSL Bump and a trusted laboratory CA.
- Spliced CONNECT tunnels expose only the CONNECT message.
- WebSocket frames after HTTP 101 are outside ICAP message capture.
- Squid self-management exclusions, cache hits not sent to this ICAP service,
  proxy-level denials before ICAP, and ICAP bypass during outages cannot be
  captured here.
- A missing response is not synthesized; the GUI shows that it has not arrived.
- Capture delivery is best effort. Queue losses and delivery failures are
  exposed as waf_http_capture_dropped_total and
  waf_http_capture_delivery_failed_total in WAF metrics.

## API

All reading routes require administrator authentication.

- GET /api/http-captures: q, method, client_ip, status, from, to, before, limit.
  Timestamps use RFC3339. Maximum page size: 200.
- GET /api/http-captures/{id}: request, response, final parts when present.
- GET /api/http-captures/{id}/body/{phase}: download saved bytes.
- Add ?preview=1 for decoded text or a HEX preview.
- POST /api/internal/http-capture: WAF metadata ingestion using service auth.

Do not remove the body volume when recreating services.

## Local integration check

With the stack and its existing lab-target network running:

    python3 scripts/test-http-capture.py

The check starts and removes a disposable local target. It compares raw binary
request/response bytes, verifies a gzip download and decoded preview, checks eight
concurrent exchanges with the same URL, and verifies capture of a generated WAF
403 page. It uses the administrator settings from .env without printing them.
Set CAPTURE_TEST_NETWORK to use another Docker network attached to the proxy.
