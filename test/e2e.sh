#!/bin/sh
# e2e test runner — runs the <slug>:test image against the fixtures in
# test/e2e/fixtures and compares exact bytes with curl.
#
# Each fixture directory holds:
#   Caddyfile         the config the image loads (mounted at /etc/caddy/Caddyfile)
#   www/              the document root (mounted at /srv/www)
#   expected/         files whose bytes must match the served response
#   expected_headers  optional "Name: value" lines that must be in the response
#   expected_status   optional "<path> <code>" lines; the path is fetched raw
#                     (--path-as-is) and the status must match exactly
#   outside/          optional extra doc root, mounted at /srv/outside
#   broken.caddy      optional config that `caddy validate` must reject
#
# The plugin is only exercised if the config names it, so every fixture that
# asserts enforced headers must put `insistent` in its Caddyfile.
set -u

IMAGE=$(sed -n 's/^Caddy Plugin: //p' ./NOTICE):test
PORT=8080
BASE=http://127.0.0.1:$PORT
WORK=$(mktemp -d)
FAILED=0

cleanup() {
  docker rm -f e2e-insistent >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT INT TERM

fail() {
  echo "FAIL: $*"
  FAILED=1
}

# run_fixture <name>
run_fixture() {
  name=$1
  dir=test/e2e/fixtures/$name
  cname=e2e-insistent

  docker rm -f "$cname" >/dev/null 2>&1 || true

  # mount the fixture's Caddyfile at the default path and its www at the doc root
  extra=""
  if [ -d "$dir/outside" ]; then
    extra="-v $PWD/$dir/outside:/srv/outside"
  fi

  # shellcheck disable=SC2086
  docker run -d --name "$cname" --no-healthcheck \
    -p 127.0.0.1:$PORT:80 \
    -v "$PWD/$dir/Caddyfile":/etc/caddy/Caddyfile \
    -v "$PWD/$dir/www":/srv/www \
    $extra \
    "$IMAGE" run --config /etc/caddy/Caddyfile --adapter caddyfile \
    >/dev/null 2>&1 || { fail "$name: container failed to start"; return; }

  # wait for the server to answer
  i=0
  while [ $i -lt 50 ]; do
    # any status counts: a fixture may legitimately 404 on /
    if curl -s -o /dev/null "$BASE/" 2>/dev/null; then break; fi
    i=$((i + 1))
    sleep 0.2
  done
  if [ $i -ge 50 ]; then
    fail "$name: server did not become ready"
    docker logs "$cname" 2>&1 | tail -5
    return
  fi

  # compare exact bytes for every expected file
  for exp in "$dir"/expected/*; do
    [ -e "$exp" ] || continue
    rel=${exp#"$dir"/expected/}
    got="$WORK/$name-$rel"
    if ! curl -fsS "$BASE/$rel" -o "$got" 2>/dev/null; then
      fail "$name: GET /$rel failed"
      continue
    fi
    if ! cmp -s "$got" "$exp"; then
      fail "$name: /$rel bytes differ"
      echo "--- expected ---"; cat "$exp"
      echo "--- got ---"; cat "$got"
    else
      echo "ok: $name /$rel"
    fi
  done

  # check expected response headers, one "Name: value" per line
  if [ -e "$dir/expected_headers" ]; then
    hdr="$WORK/$name-headers"
    curl -fsS -D - -o /dev/null "$BASE/" 2>/dev/null > "$hdr"
    while IFS= read -r line; do
      [ -n "$line" ] || continue
      if grep -q "^$line" "$hdr"; then
        echo "ok: $name header $line"
      else
        fail "$name: missing header '$line'"
      fi
    done < "$dir/expected_headers"
  fi

  # check exact status codes, one "<path> <code>" per line
  if [ -e "$dir/expected_status" ]; then
    while read -r path want; do
      [ -n "$path" ] || continue
      got=$(curl -s --path-as-is -o /dev/null -w '%{http_code}' "$BASE$path" 2>/dev/null)
      if [ "$got" = "$want" ]; then
        echo "ok: $name $path -> $want"
      else
        fail "$name $path: expected $want, got $got"
      fi
    done < "$dir/expected_status"
  fi

  docker rm -f "$cname" >/dev/null 2>&1 || true
}

# version check: the image must resolve the same caddy version as go.mod
check_version() {
  want=$(sed -n 's#.*github.com/caddyserver/caddy/v2 \(v[0-9.]*\).*#\1#p' go.mod)
  got=$(docker run --rm --entrypoint /bin/caddy "$IMAGE" version 2>/dev/null | awk '{print $1}')
  if [ "$got" = "$want" ]; then
    echo "ok: caddy version $got matches go.mod"
  else
    fail "caddy version: image has '$got', go.mod wants '$want'"
  fi
}

# validate check: a deliberately broken Caddyfile must be rejected
check_validate_rejects() {
  name=$1
  dir=test/e2e/fixtures/$name
  if docker run --rm \
    -v "$PWD/$dir/broken.caddy":/etc/caddy/Caddyfile \
    --entrypoint /bin/caddy "$IMAGE" validate --config /etc/caddy/Caddyfile --adapter caddyfile \
    >/dev/null 2>&1; then
    fail "$name: broken Caddyfile was accepted"
  else
    echo "ok: $name broken Caddyfile rejected"
  fi
}

echo "== image: $IMAGE =="
check_version

for d in test/e2e/fixtures/*/; do
  [ -d "$d" ] || continue
  run_fixture "$(basename "$d")"
done

for d in test/e2e/fixtures/*/; do
  [ -e "$d/broken.caddy" ] || continue
  check_validate_rejects "$(basename "$d")"
done

# the shipped sample config must be valid, since it is what the image carries
check_validate_accepts() {
  name=$1
  file=$2
  if docker run --rm \
    -v "$PWD/$file":/etc/caddy/Caddyfile \
    --entrypoint /bin/caddy "$IMAGE" validate --config /etc/caddy/Caddyfile --adapter caddyfile \
    >/dev/null 2>&1; then
    echo "ok: $name accepted"
  else
    fail "$name: shipped config was rejected"
  fi
}

check_validate_accepts "www/Caddyfile" www/Caddyfile

if [ "$FAILED" -ne 0 ]; then
  echo "e2e: FAILURES"
  exit 1
fi
echo "e2e: all checks passed"