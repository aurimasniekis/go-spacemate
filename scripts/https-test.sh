#!/usr/bin/env bash
# The server in a container image makes a verified HTTPS call, as a deployment
# runs it: a read-only root and the image's own user. The other side is a
# pretended SpaceMan next to it, so no third party has to be up.
#
# Its certificate is from an authority made here. The server must refuse it, and
# accept it once that authority is added to the image's own list of authorities.
# An image without that list cannot reach any HTTPS address and fails.
#
#   scripts/https-test.sh spacemate:ci
set -euo pipefail
shopt -s inherit_errexit

image=$1
peer_image=node:24-bookworm-slim
name=https-test-$$
dir=$(mktemp -d)
bundle=/etc/ssl/certs/ca-certificates.crt
password=https-test-only
origin=http://localhost:8090 # what the server is told people open

cleanup() {
  docker rm -fv "$name" "$name-peer" "$name-copy" >/dev/null 2>&1 || true
  docker network rm "$name" >/dev/null 2>&1 || true
  rm -rf "$dir"
}
trap cleanup EXIT

fail() {
  echo "$image: $*" >&2
  docker logs "$name" 2>/dev/null >&2 || true
  exit 1
}

docker create --name "$name-copy" "$image" >/dev/null
docker cp "$name-copy:$bundle" "$dir/bundle.crt" || fail "it has no certificate authorities ($bundle)"
count=$(grep -c 'BEGIN CERTIFICATE' "$dir/bundle.crt" || true)
[ "$count" -ge 50 ] || fail "only $count certificate authorities in $bundle"

openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=HTTPS test authority' \
  -keyout "$dir/ca.key" -out "$dir/ca.crt" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj '/CN=spaceman.test' \
  -keyout "$dir/peer.key" -out "$dir/peer.csr" 2>/dev/null
openssl x509 -req -in "$dir/peer.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" -CAcreateserial -days 1 \
  -extfile <(echo 'subjectAltName=DNS:spaceman.test') -out "$dir/peer.crt" 2>/dev/null
cat "$dir/bundle.crt" "$dir/ca.crt" > "$dir/trusting.crt"
chmod 0755 "$dir"
chmod 0644 "$dir"/*

docker network create "$name" >/dev/null
docker run -d --name "$name-peer" --network "$name" --network-alias spaceman.test -v "$dir:/certs:ro" "$peer_image" \
  node -e 'const fs = require("fs")
require("https").createServer({ key: fs.readFileSync("/certs/peer.key"), cert: fs.readFileSync("/certs/peer.crt") },
  (req, res) => res.writeHead(200, { "Content-Type": "application/json" }).end(`{"items":[]}`)).listen(8443)' >/dev/null

# status starts the server, connects it to the pretended SpaceMan and prints
# what the check of that connection says. Arguments are more for docker run.
status() {
  docker rm -fv "$name" >/dev/null 2>&1 || true
  docker run -d --name "$name" --network "$name" --read-only --tmpfs /tmp --cap-drop ALL \
    --security-opt no-new-privileges:true -e SPACEMATE_BOOTSTRAP_PASSWORD="$password" \
    -e SPACEMATE_HTTP_EXTERNAL_URL="$origin" -p 127.0.0.1::8090 "$@" "$image" >/dev/null
  local url csrf etag
  url=http://$(docker port "$name" 8090/tcp | head -n 1)
  for _ in $(seq 1 30); do
    curl -fsS "$url/readyz" >/dev/null 2>&1 && break
    sleep 1
  done
  api() {
    curl -fsS -b "$dir/cookies" -c "$dir/cookies" -H "Origin: $origin" -H 'Content-Type: application/json' "$@"
  }
  rm -f "$dir/cookies"
  csrf=$(api -d "{\"username\":\"admin\",\"password\":\"$password\"}" "$url/api/v1/auth/login" |
    sed -n 's/.*"csrf_token":"\([^"]*\)".*/\1/p')
  etag=$(api -D - -o /dev/null "$url/api/v1/settings/spaceman" | tr -d '\r' | sed -n 's/^etag: //Ip')
  api -X PUT -H "X-CSRF-Token: $csrf" -H "If-Match: $etag" "$url/api/v1/settings/spaceman" \
    -d '{"url":"https://spaceman.test:8443","read_token":"test-reading","inbox_token":"test-inbox"}' >/dev/null
  api "$url/api/v1/spaceman/status"
}

refused=$(status)
grep -q '"read_error":"[^"]*certificate is not trusted' <<<"$refused" ||
  fail "an unknown authority was not refused as such: $refused"

trusted=$(status -v "$dir/trusting.crt:$bundle:ro")
grep -q '"read_error":""' <<<"$trusted" || fail "the HTTPS call failed: $trusted"
echo "$image: a verified HTTPS call works ($count certificate authorities)"
