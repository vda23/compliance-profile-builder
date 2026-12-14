#!/usr/bin/env bash
set -euo pipefail
pkg=$(realpath -- "${1:?supply the Linux AMD64 package}")
scratch=$(mktemp -d)
pid=
cleanup() {
  if [[ -n $pid ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  rm -rf -- "$scratch"
}
trap cleanup EXIT
tar -xzf "$pkg" -C "$scratch"
bundle="$scratch/compliance-profile-builder-1.2.0-linux-amd64"
(cd "$bundle" && sha256sum --check --strict --status MANIFEST.sha256)
[[ $("$bundle/compliance-profile-builder" --version 2>&1) == 1.2.0 ]]
# The package can be exercised under a normal account, including offline installation.
app="$scratch/installation"
port=${CPB_SMOKE_PORT:-18473}
"$bundle/install.sh" --user "$(id -un)" --no-service --no-tls --port "$port" --install-dir "$app"
"$app/compliance-profile-builder" --host 127.0.0.1 --port "$port" --data-dir "$app/data" &
pid=$!
base="http://127.0.0.1:$port"
curl --noproxy '*' --retry 15 --retry-delay 1 --retry-connrefused -fsS "$base/api/version" | jq -e '.version == "1.2.0"' >/dev/null
curl --noproxy '*' -fsS "$base/" -o "$scratch/index.html"
grep -Fq '/static/js/core.js' "$scratch/index.html"
grep -Fq 'Designed by Kaspersky Presales Russia Team · v1.2.0' "$scratch/index.html"
curl --noproxy '*' -fsS "$base/api/projects/example_windows_password_policy/validate" | jq -e '.valid' >/dev/null
curl --noproxy '*' -fsS "$base/api/projects/example_astra_linux_baseline/export" -o "$scratch/profile.zip"
unzip -tq "$scratch/profile.zip"
if [[ -n ${CPB_XSD_DIR:-} ]]; then bash "$(dirname "$0")/check-schema.sh" "$base" "$CPB_XSD_DIR"; fi
kill "$pid"; wait "$pid"; pid=
"$bundle/install.sh" --user "$(id -un)" --no-service --no-tls --install-dir "$app"
"$app/uninstall.sh" --user "$(id -un)" --install-dir "$app" --keep-data --yes
test -s "$scratch"/compliance-profile-builder-data-backup-*/data/projects/example_windows_password_policy/benchmark-xccdf.xml
