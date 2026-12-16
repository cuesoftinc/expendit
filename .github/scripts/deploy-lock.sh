#!/usr/bin/env bash
# The Cloud Run write lock: one object per GCP project in a shared bucket, taken by every writer of that project's
# Cloud Run services and jobs (an IaC apply, a product release deploy) so two of them never write at once.
#
#   deploy-lock.sh acquire <gcp-project>...   wait for each project's lock, in sorted order, all or nothing
#   deploy-lock.sh renew                      push every held lock's expiry out by one lease
#   deploy-lock.sh release                    give every held lock back (never fails the caller)
#   deploy-lock.sh status <gcp-project>       print the holder; exit 1 while a live lock is held
#   deploy-lock.sh break <gcp-project>        delete the lock whoever holds it (an operator's tool)
#
# A lock is the object cloud-run/<project>.lock, created with ifGenerationMatch=0 so exactly one creator wins. Its body
# names the holder, the run URL, a nonce and an expiry. A holder renews (a background heartbeat after `acquire`, every
# quarter lease) so a lease is short; a holder that dies stops renewing and the lock is stale at its expiry. A waiter
# takes a stale lock over by deleting the generation it read (ifGenerationMatch), so two waiters cannot both take it.
# Release deletes only an object whose nonce is the holder's own, so a lock taken over after a stall is never freed here.
# State (project and nonce per held lock) lives in $DEPLOY_LOCK_STATE, which is how renew and release find what to act on.
#
# Env: DEPLOY_LOCK_BUCKET (one bucket for every project; default per project, see bucket_for), DEPLOY_LOCK_LEASE_SECONDS (600), DEPLOY_LOCK_MAX_LEASE_SECONDS (3600), DEPLOY_LOCK_WAIT_SECONDS (3600),
#      DEPLOY_LOCK_POLL_SECONDS (15), DEPLOY_LOCK_STATE (deploy-lock.state under $RUNNER_TEMP or $TMPDIR),
#      DEPLOY_LOCK_HEARTBEAT (1; 0 when the caller renews itself), DEPLOY_LOCK_HOLDER (the workflow run, or user@host),
#      DEPLOY_LOCK_API (https://storage.googleapis.com), DEPLOY_LOCK_ACCESS_TOKEN (else the active gcloud account).
#      DEPLOY_LOCK_BYPASS=<reason> skips the lock with a warning: only for the apply that creates the bucket.
# Needs bash, curl, jq. Fails closed: a bucket or token that cannot be reached fails `acquire`.
set -uo pipefail

# The staging project keeps the original bucket; every other project holds its own (<project>-deploy-locks), so a production
# release never depends on the staging project. DEPLOY_LOCK_BUCKET forces one bucket for every project (the tests).
bucket_for() {
  if [ -n "${DEPLOY_LOCK_BUCKET:-}" ]; then printf '%s' "$DEPLOY_LOCK_BUCKET"; return; fi
  case "$1" in sandbox-e306a) printf 'cuesoft-iac-deploy-locks' ;; *) printf '%s-deploy-locks' "$1" ;; esac
}
API=${DEPLOY_LOCK_API:-https://storage.googleapis.com}
LEASE=${DEPLOY_LOCK_LEASE_SECONDS:-600}
# No honest holder leases longer than this; a lock that claims to expire later is forged or broken, and counts as stale.
MAX_LEASE=${DEPLOY_LOCK_MAX_LEASE_SECONDS:-3600}
WAIT=${DEPLOY_LOCK_WAIT_SECONDS:-3600}
POLL=${DEPLOY_LOCK_POLL_SECONDS:-15}
STATE=${DEPLOY_LOCK_STATE:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}/deploy-lock.state}
HEARTBEAT=${DEPLOY_LOCK_HEARTBEAT:-1}
if [ -n "${DEPLOY_LOCK_HOLDER:-}" ]; then
  HOLDER=$DEPLOY_LOCK_HOLDER
elif [ -n "${GITHUB_RUN_ID:-}" ]; then
  HOLDER="${GITHUB_REPOSITORY:-}/${GITHUB_WORKFLOW:-}/${GITHUB_JOB:-}"
else
  HOLDER="$(whoami)@$(hostname -s 2>/dev/null || echo host)"
fi
RUN_URL=${DEPLOY_LOCK_RUN_URL:-}
if [ -z "$RUN_URL" ] && [ -n "${GITHUB_RUN_ID:-}" ]; then
  RUN_URL="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-}/actions/runs/${GITHUB_RUN_ID}"
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

die() { echo "::error::deploy lock: $*" >&2; exit 1; }
log() { echo "deploy lock: $*"; }

bypassed() {
  [ -n "${DEPLOY_LOCK_BYPASS:-}" ] || return 1
  echo "::warning::deploy lock bypassed (${DEPLOY_LOCK_BYPASS}); nothing stops a concurrent Cloud Run write"
}

token() {
  if [ -n "${DEPLOY_LOCK_ACCESS_TOKEN:-}" ]; then printf '%s' "$DEPLOY_LOCK_ACCESS_TOKEN"; return; fi
  if [ -n "${CLOUDSDK_AUTH_ACCESS_TOKEN:-}" ]; then printf '%s' "$CLOUDSDK_AUTH_ACCESS_TOKEN"; return; fi
  if [ -n "${GOOGLE_OAUTH_ACCESS_TOKEN:-}" ]; then printf '%s' "$GOOGLE_OAUTH_ACCESS_TOKEN"; return; fi
  gcloud auth print-access-token 2>/dev/null
}

object_name() { printf 'cloud-run%%2F%s.lock' "$1"; }

# gcs METHOD URL [body-file] -> sets CODE (HTTP status), writes the body to $work/body and headers to $work/headers.
# A network failure, 429 or 5xx is tried again three times; anything else is the answer.
gcs() {
  local method=$1 url=$2 data=${3:-} tok attempt
  for attempt in 1 2 3; do
    tok=$(token) || true
    [ -n "$tok" ] || die "no access token (set DEPLOY_LOCK_ACCESS_TOKEN or log in to gcloud)"
    (umask 077 && printf 'header = "Authorization: Bearer %s"\n' "$tok" >"$work/auth.conf")
    if [ -n "$data" ]; then
      CODE=$(curl -sS --max-time 30 --config "$work/auth.conf" -X "$method" \
        -H 'Content-Type: application/json' --data-binary "@$data" -D "$work/headers" -o "$work/body" -w '%{http_code}' \
        "$url" 2>"$work/curl.err") || CODE=000
    else
      CODE=$(curl -sS --max-time 30 --config "$work/auth.conf" -X "$method" \
        -D "$work/headers" -o "$work/body" -w '%{http_code}' "$url" 2>"$work/curl.err") || CODE=000
    fi
    case "$CODE" in 000 | 429 | 5??) sleep $((attempt * 3)) ;; *) return 0 ;; esac
  done
  return 0
}

now() { date +%s; }

lock_body() { # project nonce
  jq -n --arg project "$1" --arg nonce "$2" --arg holder "$HOLDER" --arg runUrl "$RUN_URL" \
    --argjson acquiredAt "$(now)" --argjson expiresAt "$(($(now) + LEASE))" --argjson lease "$LEASE" \
    '{project: $project, nonce: $nonce, holder: $holder, runUrl: $runUrl, acquiredAt: $acquiredAt, expiresAt: $expiresAt, lease: $lease}' \
    >"$work/lock.json"
}

# create PROJECT NONCE [GENERATION]: write the lock if absent (generation 0) or exactly as read.
write_lock() {
  lock_body "$1" "$2"
  gcs POST "$API/upload/storage/v1/b/$(bucket_for "$1")/o?uploadType=media&name=$(object_name "$1")&ifGenerationMatch=${3:-0}" "$work/lock.json"
}

# read_lock PROJECT -> CODE 200 with LOCK_GENERATION and $work/current.json, or 404 when free.
read_lock() {
  gcs GET "$API/storage/v1/b/$(bucket_for "$1")/o/$(object_name "$1")?alt=media"
  if [ "$CODE" = 200 ]; then
    LOCK_GENERATION=$(awk 'tolower($1) == "x-goog-generation:" {print $2}' "$work/headers" | tr -d '\r')
    cp "$work/body" "$work/current.json"
  fi
}

delete_lock() { gcs DELETE "$API/storage/v1/b/$(bucket_for "$1")/o/$(object_name "$1")?ifGenerationMatch=$2"; }

fail_http() { die "$1 answered HTTP $CODE: $(head -c 300 "$work/body" 2>/dev/null) $(head -c 200 "$work/curl.err" 2>/dev/null)"; }

acquire_one() {
  [ "$LEASE" -le "$MAX_LEASE" ] || die "lease ${LEASE}s exceeds the maximum ${MAX_LEASE}s"
  local project=$1 nonce deadline=$((SECONDS + WAIT)) holder expires
  nonce=$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')
  while :; do
    write_lock "$project" "$nonce"
    case "$CODE" in
      200) echo "$project $nonce" >>"$STATE"; log "took $project ($HOLDER)"; return 0 ;;
      412) ;;
      *) fail_http "creating the lock for $project" ;;
    esac
    read_lock "$project"
    case "$CODE" in
      404) continue ;;
      200) ;;
      *) fail_http "reading the lock for $project" ;;
    esac
    expires=$(jq -r '.expiresAt // 0' "$work/current.json" 2>/dev/null || echo 0)
    if ! [ "$expires" -gt 0 ] 2>/dev/null || [ "$expires" -le "$(now)" ] || [ "$expires" -gt $(($(now) + MAX_LEASE)) ]; then
      holder=$(jq -r '"\(.holder) \(.runUrl)"' "$work/current.json" 2>/dev/null || echo unknown)
      log "$project is held by an expired lock ($holder); taking it over"
      delete_lock "$project" "$LOCK_GENERATION"
      case "$CODE" in 200 | 204 | 404 | 412) continue ;; *) fail_http "removing the stale lock for $project" ;; esac
    fi
    holder=$(jq -r '"\(.holder) \(.runUrl)"' "$work/current.json" 2>/dev/null || echo unknown)
    [ "$SECONDS" -lt "$deadline" ] || die "$project is still held by $holder after ${WAIT}s"
    log "waiting for $project, held by $holder until $(date -u -r "$expires" +%H:%M:%SZ 2>/dev/null || date -u -d "@$expires" +%H:%M:%SZ 2>/dev/null || echo "$expires")"
    sleep "$POLL"
  done
}

cmd_acquire() {
  [ "$#" -gt 0 ] || die "usage: deploy-lock.sh acquire <gcp-project>..."
  if [ -s "$STATE" ]; then die "this job already holds locks ($STATE); release them first"; fi
  mkdir -p "$(dirname "$STATE")"
  : >"$STATE"
  local project
  for project in $(printf '%s\n' "$@" | sort -u); do
    # A failure inside acquire_one exits the whole script; the EXIT trap gives back what was taken.
    acquire_one "$project"
  done
  start_heartbeat
}

start_heartbeat() {
  [ "$HEARTBEAT" = 1 ] || return 0
  local every=$((LEASE / 4))
  [ "$every" -ge 1 ] || every=1
  (
    trap - EXIT
    while :; do
      sleep "$every"
      [ -s "$STATE" ] || exit 0
      "$0" renew || exit 1
    done
  ) </dev/null >/dev/null 2>&1 &
  echo $! >"$STATE.pid"
  disown 2>/dev/null || true
}

# Each held project: read the lock; push it out when it is still ours.
cmd_renew() {
  [ -s "$STATE" ] || return 0
  local project nonce
  while read -r project nonce; do
    [ -n "$project" ] || continue
    read_lock "$project"
    [ "$CODE" = 200 ] && [ "$(jq -r .nonce "$work/current.json")" = "$nonce" ] || {
      echo "::error::deploy lock: $project is no longer held by this job" >&2
      return 1
    }
    write_lock "$project" "$nonce" "$LOCK_GENERATION"
    case "$CODE" in 200 | 412) ;; *) fail_http "renewing the lock for $project" ;; esac
  done <"$STATE"
}

cmd_release() {
  [ -s "$STATE" ] || { rm -f "$STATE" "$STATE.pid"; return 0; }
  local held=$work/held project nonce attempt
  mv "$STATE" "$held" # no heartbeat renews once the state is gone
  if [ -f "$STATE.pid" ]; then
    kill "$(cat "$STATE.pid")" 2>/dev/null || true
    rm -f "$STATE.pid"
  fi
  while read -r project nonce; do
    [ -n "$project" ] || continue
    for attempt in 1 2 3; do
      read_lock "$project"
      if [ "$CODE" = 404 ]; then break; fi
      if [ "$CODE" != 200 ]; then echo "::warning::deploy lock: reading $project to release it answered HTTP $CODE; it expires on its own" >&2; break; fi
      if [ "$(jq -r .nonce "$work/current.json")" != "$nonce" ]; then
        echo "::warning::deploy lock: $project was taken over before release; leaving it" >&2
        break
      fi
      delete_lock "$project" "$LOCK_GENERATION"
      case "$CODE" in 200 | 204 | 404) log "released $project"; break ;; 412) ;; *) echo "::warning::deploy lock: releasing $project answered HTTP $CODE; it expires on its own" >&2; break ;; esac
    done
  done <"$held"
  return 0
}

cmd_status() {
  [ "$#" -eq 1 ] || die "usage: deploy-lock.sh status <gcp-project>"
  read_lock "$1"
  case "$CODE" in
    404) echo "$1: free"; return 0 ;;
    200) ;;
    *) fail_http "reading the lock for $1" ;;
  esac
  cat "$work/current.json"; echo
  expires=$(jq -r '.expiresAt // 0' "$work/current.json")
  if ! [ "$expires" -gt 0 ] 2>/dev/null || [ "$expires" -le "$(now)" ] || [ "$expires" -gt $(($(now) + MAX_LEASE)) ]; then
    echo "$1: expired"
    return 0
  fi
  echo "$1: held"
  return 1
}

cmd_break() {
  [ "$#" -eq 1 ] || die "usage: deploy-lock.sh break <gcp-project>"
  read_lock "$1"
  [ "$CODE" = 404 ] && { echo "$1: free"; return 0; }
  [ "$CODE" = 200 ] || fail_http "reading the lock for $1"
  cat "$work/current.json"; echo
  delete_lock "$1" "$LOCK_GENERATION"
  case "$CODE" in 200 | 204 | 404) log "broke $1" ;; *) fail_http "breaking the lock for $1" ;; esac
}

command=${1:-}
[ "$#" -gt 0 ] && shift
if bypassed; then exit 0; fi
case "$command" in
  acquire)
    # A failed acquire gives back every lock already taken.
    trap 'rc=$?; trap - EXIT; if [ "$rc" -ne 0 ]; then cmd_release >/dev/null 2>&1; fi; rm -rf "$work"' EXIT
    cmd_acquire "$@"
    ;;
  renew) cmd_renew ;;
  release) cmd_release ;;
  status) cmd_status "$@" ;;
  break) cmd_break "$@" ;;
  *) die "usage: deploy-lock.sh acquire|renew|release|status|break" ;;
esac
