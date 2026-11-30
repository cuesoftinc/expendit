#!/usr/bin/env bash
# Writes each Cloud Run service's newest revision and the release version into the Datadog release_versions table,
# keyed <project>/<revision> so the same revision name in two projects keeps two rows.
# Usage: datadog-release-version.sh <created|ready> <version> <project> <service>...
# Env: DATADOG_RELEASE_LOOKUP_API_KEY, DATADOG_RELEASE_LOOKUP_APP_KEY (write-only to reference tables).
set -euo pipefail

TABLE_ID=6233d591-c879-461c-a50a-a6dd17ba5923
ROWS_URL="https://api.datadoghq.com/api/v2/reference-tables/tables/${TABLE_ID}/rows"

usage() {
  echo "usage: datadog-release-version.sh <created|ready> <version> <project> <service>..." >&2
  exit 2
}

[ "$#" -ge 4 ] || usage
which_revision=$1
version=$2
project=$3
shift 3

case "$which_revision" in
  created) field=status.latestCreatedRevisionName ;;
  ready) field=status.latestReadyRevisionName ;;
  *) usage ;;
esac

[[ "$project" =~ ^[a-z][a-z0-9-]*$ ]] || { echo "::error::project '$project' is not a GCP project id" >&2; exit 2; }
[[ "$version" =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] || { echo "::error::version '$version' is not a release tag or sha-<7>" >&2; exit 2; }
: "${DATADOG_RELEASE_LOOKUP_API_KEY:?DATADOG_RELEASE_LOOKUP_API_KEY is empty}"
: "${DATADOG_RELEASE_LOOKUP_APP_KEY:?DATADOG_RELEASE_LOOKUP_APP_KEY is empty}"

rows=""
for service in "$@"; do
  revision=$(gcloud run services list --project "$project" --filter "metadata.name=$service" --format "value($field)")
  [[ "$revision" =~ ^[a-z][a-z0-9-]*$ ]] || { echo "::error::no single $which_revision revision for $project/$service: '$revision'" >&2; exit 1; }
  key="$project/$revision"
  rows="${rows:+$rows,}{\"id\":\"$key\",\"type\":\"row\",\"attributes\":{\"values\":{\"revision\":\"$key\",\"version\":\"$version\"}}}"
  echo "$project/$service: $key -> $version"
done

printf 'header = "DD-API-KEY: %s"\nheader = "DD-APPLICATION-KEY: %s"\nheader = "content-type: application/json"\n' \
  "$DATADOG_RELEASE_LOOKUP_API_KEY" "$DATADOG_RELEASE_LOOKUP_APP_KEY" |
  curl --silent --show-error --fail-with-body --retry 4 --retry-all-errors --max-time 30 \
    --config - --request POST --data "{\"data\":[$rows]}" --output /dev/null "$ROWS_URL"
echo "Datadog release_versions updated"
