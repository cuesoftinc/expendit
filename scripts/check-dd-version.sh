#!/usr/bin/env bash
# Fails when a Cloud Run deploy statement in a workflow does not set DD_VERSION.
set -uo pipefail
cd "$(dirname "$0")/.."
shopt -s nullglob
files=(.github/workflows/*.yml .github/workflows/*.yaml)
[ "${#files[@]}" -gt 0 ] || { echo "no workflows found" >&2; exit 1; }
out=$(awk '
  function flush() {
    if (stmt != "" && stmt ~ /gcloud run (deploy|services update|jobs update|jobs deploy)/) {
      n++
      if (stmt !~ /DD_VERSION=/) { bad++; printf "VIOLATION %s:%d: %s\n", FILENAME, start, substr(stmt, 1, 120) }
    }
    stmt = ""
  }
  FNR == 1 { flush() }
  {
    if (stmt == "") start = FNR
    line = $0
    cont = (line ~ /\\[ \t]*$/)
    sub(/\\[ \t]*$/, "", line)
    stmt = stmt " " line
    if (!cont) flush()
  }
  END { flush(); printf "checked %d statements, %d violations\n", n, bad }
' "${files[@]}") || { echo "check broke" >&2; exit 1; }
echo "$out"
count=$(sed -n 's/^checked \([0-9]*\) statements.*/\1/p' <<<"$out")
[ "${count:-0}" -gt 0 ] || { echo "read zero statements" >&2; exit 1; }
grep -q '^VIOLATION' <<<"$out" && exit 3
exit 0
