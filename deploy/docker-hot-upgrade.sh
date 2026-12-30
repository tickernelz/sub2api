#!/bin/sh
set -eu

container=sub2api
image=
pull=1
ready_timeout=310

usage() {
  cat <<'USAGE'
Usage: docker-hot-upgrade.sh [-c container] [-i image] [--no-pull]

Installs the sub2api binary of an image into the running container and switches
to it without closing the port. Streams that are already open finish on the old
worker in the background; the script returns once the new worker serves.

  -c NAME     container to upgrade (default: sub2api)
  -i IMAGE    image to install (default: the image the container was created from)
  --no-pull   use the local copy of the image

Exit codes: 0 switched, 1 failed and the old version still serves,
2 bad usage, 3 the container cannot switch live and must be recreated.
USAGE
}

die() {
  code=$1
  shift
  printf 'docker-hot-upgrade: %s\n' "$*" >&2
  exit "$code"
}

while [ $# -gt 0 ]; do
  case $1 in
    -c) [ $# -ge 2 ] || die 2 '-c needs a container name'; container=$2; shift 2 ;;
    -i) [ $# -ge 2 ] || die 2 '-i needs an image'; image=$2; shift 2 ;;
    --no-pull) pull=0; shift ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done

in_container() {
  docker exec -u sub2api "$container" sh -c "$1"
}

workers() {
  in_container '
    for dir in /proc/[0-9]*; do
      gen=$(tr "\0" "\n" 2>/dev/null <"$dir/environ" |
        sed -n "/^SUB2API_WORKER=1$/s/.*/w/p; s/^SUB2API_WORKER_GENERATION=//p" | sort | tr -d "\n")
      ppid=$(sed -n "s/^PPid:[[:space:]]*//p" "$dir/status" 2>/dev/null)
      case $gen in *w) [ "$ppid" = 1 ] && echo "${gen%w} ${dir#/proc/}" ;; esac
    done | sort -n
    true'
}

version_of() {
  in_container "$1 -version 2>&1" | sed -n 's/.*Sub2API \([^ ]*\) (commit: \([^,)]*\).*/\1 (\2)/p'
}

[ "$(docker inspect -f '{{.State.Running}}' "$container" 2>/dev/null)" = true ] ||
  die 1 "container $container is not running"
[ -n "$image" ] || image=$(docker inspect -f '{{.Config.Image}}' "$container")

in_container '/app/sub2api -graceful-check' >/dev/null 2>&1 ||
  die 3 "$container runs a version without live switching"
before=$(workers | tail -n 1)
[ -n "$before" ] || die 3 "$container has no supervised worker"
old_version=$(version_of "/proc/${before#* }/exe")

[ "$pull" = 0 ] || docker pull -q "$image" >/dev/null

in_container 'mkdir /app/.upgrade' 2>/dev/null ||
  die 1 "another upgrade is running; if not, remove /app/.upgrade in $container"
work=$(mktemp -d)
swapped=0
cleanup() {
  status=$?
  trap - EXIT
  rm -rf "$work"
  if [ "$swapped" = 1 ]; then
    in_container '
      if [ -f /app/.upgrade/previous/sub2api ]; then
        mv -f /app/.upgrade/previous/sub2api /app/sub2api
      fi
      if [ -d /app/.upgrade/previous/resources ]; then
        rm -rf /app/resources
        mv /app/.upgrade/previous/resources /app/resources
      fi' || true
  fi
  in_container 'rm -rf /app/.upgrade' || true
  exit "$status"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

docker save "$image" | tar -xf - -C "$work" ||
  die 1 "could not save $image"
topdown=$(sed 's/.*"Layers":\[//; s/\].*//' "$work/manifest.json" | tr ',' '\n' | tr -d '"' |
  awk '{layer[NR] = $0} END {for (i = NR; i >= 1; i--) print layer[i]}')
mkdir -p "$work/out"
for name in sub2api resources; do
  for layer in $topdown; do
    if tar -tf "$work/$layer" | grep -q "^app/$name\(/\|$\)"; then
      tar -xf "$work/$layer" -C "$work/out" "app/$name" || die 1 "could not unpack app/$name from $image"
      break
    fi
  done
  [ -e "$work/out/app/$name" ] || die 1 "$image has no app/$name"
done
tar -C "$work/out/app" -cf - sub2api resources |
  docker exec -i -u sub2api "$container" tar -C /app/.upgrade -xf - ||
  die 1 "could not copy $image into $container"
in_container '/app/.upgrade/sub2api -graceful-check' >/dev/null 2>&1 ||
  die 3 "$image has no live switching; recreate the container to install it"

trap '' HUP INT TERM
started=$(date +%s)
swapped=1
in_container '
  set -e
  mkdir /app/.upgrade/previous
  cp -p /app/sub2api /app/.upgrade/previous/partial
  mv /app/.upgrade/previous/partial /app/.upgrade/previous/sub2api
  mv /app/resources /app/.upgrade/previous/resources
  mv /app/.upgrade/resources /app/resources
  mv -f /app/.upgrade/sub2api /app/sub2api
  kill -HUP 1'

while :; do
  events=$(docker logs --since "$started" "$container" 2>&1 | grep -F '[Supervisor]' || true)
  case $events in
    *'Blue-green switch complete'*|*'is READY and serving'*) break ;;
    *'[Supervisor] ERROR'*)
      printf '%s\n' "$events" >&2
      die 1 "the new worker did not start; $old_version still serves" ;;
  esac
  [ $(($(date +%s) - started)) -lt "$ready_timeout" ] ||
    die 1 "the new worker was not ready in ${ready_timeout}s; $old_version still serves"
  sleep 0.2
done
swapped=0

running=$(workers)
serving=$(printf '%s\n' "$running" | tail -n 1)
printf '%s: %s -> %s, serving after %ss; %s old worker(s) finishing open streams\n' \
  "$container" "$old_version" "$(version_of "/proc/${serving#* }/exe")" \
  "$(($(date +%s) - started))" "$(($(printf '%s\n' "$running" | wc -l) - 1))"
