#!/usr/bin/env bash
set -euo pipefail
old=$(realpath -- "${1:?archive 1.1.0}")
new=$(realpath -- "${2:?archive 1.1.2}")
name=compliance-profile-builder
work=$(mktemp -d)
pid=
cleanup() {
  if [[ -n $pid ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  rm -rf -- "$work"
}
trap cleanup EXIT
printf '%s  %s\n' a8070a6bff2d35f7a1d9dc041b77d6f67465d7aab025bb1c0a7af3d64756e9d5 "$old" | sha256sum -c
tar -xzf "$old" -C "$work"
app=$work/installation
"$work/$name-1.1.0-linux-amd64/install.sh" --user "$(id -un)" --no-service --no-tls --install-dir "$app"
printf '{"concepts":{}}\n' > "$app/data/knowledge/user-knowledge.json"
cp -R "$app/data/projects/example_windows_password_policy" "$app/data/projects/user-edited"
data_hash() { (cd "$app" && find data -type f -print0 | sort -z | xargs -0 sha256sum); }
data_hash > "$work/before"
updater=$(dirname -- "$new")/update.sh
port=${CPB_UPDATE_TEST_PORT:-18479}
"$app/$name" --host 127.0.0.1 --port "$port" --data-dir "$app/data" &
pid=$!
curl --noproxy '*' --retry 12 --retry-connrefused --retry-delay 1 -fsS "http://127.0.0.1:$port/api/version" | jq -e '.version == "1.1.0"'
if "$updater" --install-dir "$app" --archive "$new"; then echo 'Expected a live manual instance to be protected' >&2; exit 1; fi
kill "$pid"; wait "$pid"; pid=
if "$updater" --install-dir "$app" --archive "$new" --sha256 "$(printf '%064d' 0)"; then exit 1; fi
[[ $("$app/$name" --version 2>&1) == 1.1.0 ]]
"$updater" --install-dir "$app" --archive "$new"
"$app/update.sh" --install-dir "$app" --archive "$new"
[[ $("$app/$name" --version 2>&1) == 1.1.2 ]]
diff "$work/before" <(data_hash)
"$app/update.sh" --install-dir "$app" --rollback
[[ $("$app/$name" --version 2>&1) == 1.1.0 ]]
diff "$work/before" <(data_hash)
# Recover a transaction interrupted after replacing the executable.
"$updater" --install-dir "$app" --archive "$new"
mv -- "$app/.cpb-updates/previous" "$app/.cpb-updates/pending"
"$updater" --install-dir "$app" --rollback
[[ $("$app/$name" --version 2>&1) == 1.1.0 ]]
diff "$work/before" <(data_hash)
echo 'PASS: 1.1.0 to 1.1.2 offline, busy instance, bad digest, repeat, rollback, interrupted update and data hashes.'
