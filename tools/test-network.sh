#!/usr/bin/env bash
# Run only on a disposable systemd runner.
set -euo pipefail
prior=$(realpath "$1"); archive=$(realpath "$2"); helper=$(dirname "$archive")/update.sh
name=compliance-profile-builder
for u in "$name.service" "$name.socket"; do [[ $(systemctl show "$u" -p LoadState --value) == not-found ]]; done
tmp=$(mktemp -d /var/lib/cpb-net-XXXXXXXX)
chmod 755 "$tmp"
app=$tmp/installation
ns=cpb-client-$$
cleanup() {
  local code=$?
  trap - EXIT
  if (( code )); then journalctl -u "$name" -n 40 --no-pager; fi
  if [[ -x $app/uninstall.sh ]]; then bash "$app/uninstall.sh" --user cpbnetci --install-dir "$app" --yes --purge-data || true; fi
  ip netns del "$ns" || true
  rm -rf -- "$tmp"
  exit "$code"
}
trap cleanup EXIT
ip netns add "$ns"
ip link add cpb-test-host type veth peer name cpb-client
ip link set cpb-client netns "$ns"
ip addr add 192.0.2.1/30 dev cpb-test-host
ip link set cpb-test-host up
ip -n "$ns" addr add 192.0.2.2/30 dev cpb-client
ip -n "$ns" link set cpb-client up
ip -n "$ns" link set lo up
printf '%s  %s\n' 7b1821df8e4aadb89d5c2abcf7f9bfb767e146273180635082996f9496dae102 "$prior" | sha256sum -c
tar -xzf "$prior" -C "$tmp"; tar -xzf "$archive" -C "$tmp"
fqdn=$(hostname -f)
client() { ip netns exec "$ns" curl --noproxy '*' -fsS --max-time 4 "$@"; }
verify() {
  local scheme=$1 port=$2
  shift 2
  for host in 192.0.2.1 "$fqdn"; do
    client "$@" --resolve "$fqdn:$port:192.0.2.1" "$scheme://$host:$port/api/version" | jq -e '.version=="1.2.0"'
    client "$@" --resolve "$fqdn:$port:192.0.2.1" "$scheme://$host:$port/" -o "$tmp/editor"
    grep -Fq 'id="btn-new-project"' "$tmp/editor"
  done
}
"$tmp/$name-1.1.1-linux-amd64/install.sh" --user cpbnetci --install-dir "$app" --no-tls --port 19475
if client http://192.0.2.1:19475/; then exit 1; fi
bash "$helper" --network --install-dir "$app" --archive "$archive" | tee "$tmp/upgrade"
grep -Fq 'http://192.0.2.1:19475/' "$tmp/upgrade"
verify http 19475
bash "$helper" --network --install-dir "$app" --archive "$archive" | grep -F 'http://192.0.2.1:19475/'
bash "$helper" --rollback --install-dir "$app"
if client http://192.0.2.1:19475/; then exit 1; fi
"$app/uninstall.sh" --user cpbnetci --install-dir "$app" --yes --purge-data
long_name=runnervmdxvd2.oyjyvzs5hu5elgto0o55h4yjsc.gx.internal.cloudapp.net
[[ ${#long_name} == 65 ]]
"$tmp/$name-1.2.0-linux-amd64/install.sh" --user cpbnetci --install-dir "$app" --cn "$long_name" | tee "$tmp/install"
grep -Fq 'https://192.0.2.1:8443/' "$tmp/install"
verify https 8443 --cacert "$app/certs/server.crt"
fqdn=$long_name
verify https 8443 --cacert "$app/certs/server.crt"
echo 'PASS: HTTPS certificate and SAN for a 65-character DNS name.'
echo 'PASS: remote workstation, IP and DNS Host, HTTPS default, custom HTTP port, 1.1.1 upgrade, repeat and network rollback.'
