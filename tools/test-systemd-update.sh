#!/usr/bin/env bash
# Integration test for an isolated, disposable systemd machine.
set -euo pipefail
old=$(realpath -- "${1:?archive 1.1.0}")
new=$(realpath -- "${2:?archive 1.1.1}")
updater=$(dirname -- "$new")/update.sh
name=compliance-profile-builder
unit=$name.service
socket=$name.socket
fragment=/etc/systemd/system/$unit
user=cpbci111
[[ $EUID == 0 && -d /run/systemd/system ]]
for u in "$unit" "$socket"; do [[ $(systemctl show "$u" -p LoadState --value) == not-found ]]; done
[[ ! -e $fragment.d ]] && ! id "$user" >/dev/null 2>&1 || { echo 'Test needs an unused instance' >&2; exit 1; }
work=$(mktemp -d /var/lib/cpb-test-XXXXXXXX)
chmod 0755 "$work"
app=$work/app
cleanup() {
  local code=$?
  trap - EXIT
  if (( code )); then journalctl -u "$unit" -u "$socket" --no-pager -n 65 >&2 || true; fi
  systemctl disable --now "$socket" >/dev/null 2>&1 || true
  systemctl disable --now "$unit" >/dev/null 2>&1 || true
  rm -f -- "$fragment" "/etc/systemd/system/$socket" "$fragment.d/test.conf"
  rmdir "$fragment.d" 2>/dev/null || true
  systemctl daemon-reload
  id "$user" >/dev/null 2>&1 && userdel "$user"
  rm -rf -- "$work"
  exit "$code"
}
trap cleanup EXIT
printf '%s  %s\n' a8070a6bff2d35f7a1d9dc041b77d6f67465d7aab025bb1c0a7af3d64756e9d5 "$old" | sha256sum -c
tar -xzf "$old" -C "$work"
"$work/$name-1.1.0-linux-amd64/install.sh" --install-dir "$app" --user "$user" --host 127.0.0.1 --port 19473 --cn localhost
mkdir "$fragment.d"
cat > "$work/gate" <<GATE
#!/bin/sh
if [ -f "$work/deny-candidate" ] && [ "\$("$app/$name" --version 2>&1)" = 1.1.1 ]; then echo CPB_TEST_DENIED_CANDIDATE >&2; exit 1; fi
if [ -f "$work/delay" ]; then sleep 2; fi
exit 0
GATE
chmod 0755 "$work/gate"
printf '[Service]\nExecStartPre=%s/gate\nEnvironment=CPB_ALLOWED_ORIGINS=https://profiles.test\n' "$work" > "$fragment.d/test.conf"
systemctl daemon-reload
url=https://127.0.0.1:19473/api
request=(curl --noproxy '*' --max-time 20 --cacert "$app/certs/server.crt" --fail --silent --show-error)
"${request[@]}" -H 'Content-Type: application/json' -d '{"project_id":"sentinel","benchmark_id":"b","title":"Private","description":"Upgrade test"}' "$url/projects" >/dev/null
"${request[@]}" -H 'Content-Type: application/json' -d '{"data":{"concepts":{},"synonyms":{"add":[["patch-window","maintenance"]],"hide":[]}}}' "$url/knowledge/user" >/dev/null
hash_data() { (cd "$app" && find data certs -type f -print0 | sort -z | xargs -0 sha256sum); }
hash_data > "$work/data-before"
sha256sum "$fragment" "$fragment.d/test.conf" > "$work/unit-hashes"
touch "$work/deny-candidate"
if "$updater" --archive "$new" --install-dir "$app"; then echo 'Candidate should have failed its start' >&2; exit 1; fi
journalctl -u "$unit" --no-pager > "$work/journal"
grep -Fq CPB_TEST_DENIED_CANDIDATE "$work/journal"
rm "$work/deny-candidate"
"${request[@]}" "$url/version" | jq -e '.version == "1.1.0"'
[[ ! -e $app/.cpb-updates/pending && ! -e /etc/systemd/system/$socket ]]
diff "$work/data-before" <(hash_data)
"$updater" --archive "$new" --install-dir "$app"
"${request[@]}" "$url/version" | jq -e '.version == "1.1.1"'
sha256sum -c "$work/unit-hashes"
diff "$work/data-before" <(hash_data)
systemctl is-active --quiet "$socket"
systemctl is-enabled --quiet "$socket"
pid=$(systemctl show -p MainPID --value "$unit")
"$app/update.sh" --archive "$new" --install-dir "$app"
[[ $(systemctl show -p MainPID --value "$unit") == "$pid" ]]
touch "$work/delay"
printf '{"title":"Saved during restart"}%65536s' '' > "$work/request"
"${request[@]}" --trace-ascii "$work/trace" --limit-rate 16k -X PUT -H 'Content-Type: application/json' --data-binary "@$work/request" "$url/projects/sentinel/benchmark" > "$work/write-result" &
writer=$!
for ((i=0; i<100; i++)); do grep -q '=> Send data' "$work/trace" 2>/dev/null && break; sleep .05; done
grep -q '=> Send data' "$work/trace"
systemctl restart --no-block "$unit"
for ((i=0; i<250; i++)); do [[ $(systemctl show -p SubState --value "$unit") == start-pre ]] && break; sleep .05; done
[[ $(systemctl show -p SubState --value "$unit") == start-pre ]]
# Exactly one HTTPS request, with no reconnect retries, sent while the successor is starting.
"${request[@]}" "$url/version" | jq -e '.version == "1.1.1"'
wait "$writer"
grep -Fq 'Saved during restart' "$app/data/projects/sentinel/benchmark-xccdf.xml"
rm "$work/delay"
hash_data > "$work/data-after"
"$app/update.sh" --rollback --install-dir "$app"
"${request[@]}" "$url/version" | jq -e '.version == "1.1.0"'
diff "$work/data-after" <(hash_data)
sha256sum -c "$work/unit-hashes"
echo 'PASS: live 1.1.0 migration, TLS, custom port, unit overrides, forced failure and automatic rollback, saved in-flight edit and queued HTTPS request.'
