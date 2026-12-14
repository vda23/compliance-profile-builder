#!/usr/bin/env bash
set -euo pipefail
old=$(realpath "${1:?archive from revision 1}")
new=$(realpath "${2:?archive from revision 2}")
name=compliance-profile-builder
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
echo "895bd690f2cd651458dc8d9409be054d31af1de7550c596e8c211b1037ced5da  $old" | sha256sum -c
tar -xzf "$old" -C "$stage"
src=$stage/$name-1.2.0-linux-amd64
app=$stage/app
"$src/install.sh" --no-service --no-tls --user "$(id -un)" --install-dir "$app"
update=("$(dirname "$new")/update.sh" --no-service --install-dir "$app")
echo '{}' > "$app/data/knowledge/user-knowledge.json"
# An unknown executable with the same semantic version must still be rejected.
printf '\0' >> "$app/$name"
if "${update[@]}" --archive "$new" > "$stage/rejection" 2>&1; then exit 1; fi
grep -Fq 'Под этим номером' "$stage/rejection"
cp "$src/$name" "$app/$name"
"${update[@]}" --archive "$new"
if cmp -s "$src/$name" "$app/$name"; then exit 1; fi
"${update[@]}" --archive "$new"
"${update[@]}" --rollback
cmp "$src/$name" "$app/$name"
grep -Fxq '{}' "$app/data/knowledge/user-knowledge.json"
echo 'PASS: 1.2.0 revision upgrade, unknown build rejection, repeat and rollback.'
