#!/usr/bin/env bash
# Run against a disposable smoke installation; the complete-catalog project is created and removed.
set -euo pipefail
base=${1:?disposable server URL}
schemas=${2:?OpenSCAP schemas directory}
tmp=$(mktemp -d); trap 'rm -rf -- "$tmp"' EXIT
call() { curl --noproxy '*' -fsS "$@"; }
api="$base/api"
project=ci_full_catalog
call -H 'Content-Type: application/json' --data '{"project_id":"ci_full_catalog","benchmark_id":"xccdf_custom_benchmark_catalog","title":"Catalog acceptance","description":"All technical entries"}' "$api/projects" >/dev/null
call -H 'Content-Type: application/json' --data '{"id":"xccdf_custom_profile_catalog","title":"All","description":"All available checks"}' "$api/projects/$project/profiles" >/dev/null
call "$api/catalog" > "$tmp/catalog.json"
jq -e '[.entries[]|select(.manual==false)]|length==87' "$tmp/catalog.json" >/dev/null
while IFS= read -r body; do
  call -H 'Content-Type: application/json' --data "$body" "$api/projects/$project/catalog-checks" >/dev/null
done < <(jq -c '.entries[]|select(.manual==false)|{entry_id:.id}' "$tmp/catalog.json")
for id in example_astra_linux_baseline example_windows_password_policy "$project"; do
  call "$api/projects/$id/export" -o "$tmp/$id.zip"
  unzip -qo "$tmp/$id.zip" -d "$tmp/$id"
  xmllint --nonet --noout --schema "$schemas/xccdf/1.1/xccdf-schema.xsd" "$tmp/$id/benchmark-xccdf.xml"
  for file in "$tmp/$id"/*-oval.xml; do xmllint --nonet --noout --schema "$schemas/oval/5.11.2/oval-definitions-schema.xsd" "$file"; done
done
call -X DELETE "$api/projects/$project" >/dev/null
