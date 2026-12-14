#!/usr/bin/env bash
# Only run on a disposable systemd host without a previous installation.
set -Eeuo pipefail
format=${1:?deb or rpm}
files=$(realpath "$2")
name=compliance-profile-builder
root=/opt/$name
payload=/usr/lib/$name
units=/etc/systemd/system
work=$(mktemp -d)
trap 'echo "Failure at line $LINENO: $BASH_COMMAND" >&2' ERR
trap 'code=$?; if ((code)); then journalctl -u "$name" -u "$name.socket" --no-pager -n 40; fi; rm -rf -- "$work"' EXIT
[[ $EUID == 0 && -d /run/systemd/system && ! -e $root && ! -e $payload && ! -e /etc/$name ]]
for u in "$name.service" "$name.socket"; do
    [[ $(systemctl show -p LoadState --value "$u") == not-found ]]
done
case $format in
    deb) manager=(apt-get -y); reinstall=(--reinstall install) ;;
    rpm) manager=(dnf -y); reinstall=(reinstall) ;;
    *) exit 2 ;;
esac
vendor='Kaspersky Presales Russia Team'
installed_revision=
package() {
    local revision=$1
    shift
    if [[ $format == deb ]]; then
        "${manager[@]}" "$@" "$files/${name}_1.2.0-${revision}_amd64.deb"
        [[ $(dpkg-query -W -f='${Version}' "$name") == "1.2.0-$revision" ]]
    else
        "${manager[@]}" "$@" "$files/$name-1.2.0-$revision.x86_64.rpm"
        [[ $(rpm -q --qf '%{VERSION}-%{RELEASE}' "$name") == "1.2.0-$revision" ]]
    fi
    installed_revision=$revision
    if [[ $revision == 2 ]]; then
        if [[ $format == deb ]]; then
            [[ $(dpkg-query -W -f='${Vendor}|${Origin}|${Maintainer}' "$name") == "$vendor|$vendor|$vendor <vda23@users.noreply.github.com>" ]]
        else
            [[ $(rpm -q --qf '%{VENDOR}|%{PACKAGER}' "$name") == "$vendor|$vendor" ]]
        fi
        echo "PASS: installed $format inventory metadata for $vendor."
    fi
}
check_service() {
    local port=$1 version=${2:-1.2.0}
    for u in "$name.service" "$name.socket"; do
        systemctl is-enabled --quiet "$u"
        systemctl is-active --quiet "$u"
    done
    local url="https://127.0.0.1:$port"
    local -a get=(curl --noproxy '*' --max-time 5 -fsS --cacert "$root/certs/server.crt")
    [[ $("${get[@]}" "$url/api/version") == "{\"version\":\"$version\"}" ]]
    "${get[@]}" "$url/" -o "$work/index"
    grep -Fq 'id="btn-new-project"' "$work/index"
    [[ $(stat -c '%u:%a' "$root/certs/server.key") == 0:640 ]]
    if [[ $version == 1.2.0 ]]; then
        if [[ $installed_revision == 2 ]]; then
            grep -Fq "Designed by $vendor · v$version" "$work/index"
        else
            if grep -Fq "Designed by $vendor" "$work/index"; then exit 1; fi
        fi
        [[ -f $root/.cpb-native ]]
        cmp "$payload/$name" "$root/$name"
        (cd "$payload" && sha256sum --check --strict --status MANIFEST.sha256)
    fi
}
snapshot() {
    echo '{"concepts":{}}' > "$root/data/knowledge/user-knowledge.json"
    cp -R "$root/data/projects/example_windows_password_policy" "$root/data/projects/edited"
    chown -R cpbuilder:cpbuilder "$root/data"
    (cd "$root" && find certs data -type f -print0 | sort -z | xargs -0 sha256sum) > "$work/hashes"
    sha256sum "$units/$name.service" "$units/$name.socket" > "$work/units"
}
check_data() { (cd "$root" && sha256sum --check --strict --status "$work/hashes"); }
remove_package() {
    "${manager[@]}" remove "$name"
    [[ ! -e $payload/transaction && ! -e $root/$name && ! -e $units/$name.service && ! -e $units/$name.socket ]]
    if systemctl is-active --quiet "$name" || systemctl is-active --quiet "$name.socket"; then exit 1; fi
    check_data
}
# Exercise both a default installation and explicit first-install port selection.
mkdir "/etc/$name"
echo 65536 > "/etc/$name/port"
if bash "$files/preflight"; then exit 1; fi
rm "/etc/$name/port"
if [[ $format == rpm ]]; then echo 19443 > "/etc/$name/port"; port=19443; else port=8443; fi
package 1 install
check_service "$port"
snapshot
echo 19444 > "/etc/$name/port"
package 2 install
check_service "$port"
package 2 "${reinstall[@]}"
check_service "$port"
sha256sum -c "$work/units"
remove_package
package 2 install
check_service "$port"
sha256sum -c "$work/units"
remove_package
# A clean revision 2 installation must work without any old package or retained files.
mv "$root" "$work/recovered"
echo "$port" > "/etc/$name/port"
package 2 install
check_service "$port"
snapshot
remove_package
echo "PASS: $format installation, package upgrade, reinstall, removal, recovery and TLS on port $port."

# Start over in the isolated runner and migrate the published archive.
mv "$root" "$work/previous"
# DNF may autoremove OpenSSL with the RPM. The standalone 1.1.2 installer requires it.
if [[ $format == rpm ]]; then dnf -y install openssl; fi
old=$name-1.1.2-linux-amd64
printf '%s  %s\n' 4e99f2517f0a1da3d81fd2b30656f57e585496841ec5fcdfe71510643fcf2d28 "$files/$old.tar.gz" | sha256sum -c
tar -xzf "$files/$old.tar.gz" -C "$work"
bash "$work/$old/install.sh" --cn localhost --port 19445
check_service 19445 1.1.2
snapshot
package 2 install
check_service 19445
sha256sum -c "$work/units"
check_data
remove_package
echo "PASS: 1.1.2 to $format with custom port, projects, knowledge, keys, certificates and systemd units."
