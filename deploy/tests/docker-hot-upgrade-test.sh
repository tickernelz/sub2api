#!/bin/sh
set -eu

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$repo_root"

fail() {
  printf 'docker hot upgrade test failed: %s\n' "$1" >&2
  exit 1
}

sh -n deploy/docker-hot-upgrade.sh

for event in 'Blue-green switch complete' 'is READY and serving' '[Supervisor] ERROR'; do
  grep -Fq "$event" deploy/docker-hot-upgrade.sh || fail "the script no longer waits for: $event"
  grep -Fq "$event" backend/internal/server/graceful/supervisor_unix.go || fail "the supervisor no longer logs: $event"
done

printf 'docker hot upgrade test passed\n'
