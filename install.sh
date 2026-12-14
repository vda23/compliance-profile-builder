#!/usr/bin/env bash
set -euo pipefail
umask 077
src=$(cd -- "$(dirname -- "$0")" && pwd -P)
dir=/opt/compliance-profile-builder
user=cpbuilder
host=0.0.0.0
port='' cert='' key='' no_service=0 tls=1
cn=$(hostname -f 2>/dev/null || hostname)
days=365
die() { echo "$*" >&2; exit 1; }
usage() { echo 'install.sh [--install-dir DIR] [--user USER] [--host ADDRESS] [--port PORT] [--cert PEM --key PEM | --no-tls] [--cn NAME] [--cert-days DAYS] [--no-service]'; }
while (( $# )); do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --no-service) no_service=1; shift ;;
    --no-tls) tls=0; shift ;;
    --install-dir|--user|--host|--port|--cert|--key|--cn|--cert-days)
      (( $# >= 2 )) || die "Нет значения для $1"
      case "$1" in
        --install-dir) dir=$2 ;; --user) user=$2 ;; --host) host=$2 ;; --port) port=$2 ;;
        --cert) cert=$2 ;; --key) key=$2 ;; --cn) cn=$2 ;; --cert-days) days=$2 ;;
      esac; shift 2 ;;
    *) die "Неизвестный ключ: $1" ;;
  esac
done
[[ $(uname -s)/$(uname -m) == Linux/x86_64 ]] || die 'Требуется Linux AMD64.'
[[ -n $port ]] || { if (( tls )); then port=8443; else port=8000; fi; }
[[ $port =~ ^[1-9][0-9]{0,4}$ && $port -le 65535 ]] || die 'Недопустимый порт'
[[ $host =~ ^[A-Za-z0-9.:-]+$ && $cn =~ ^[A-Za-z0-9.-]+$ && $days =~ ^[1-9][0-9]{0,3}$ ]] || die 'Проверьте host, CN и срок действия сертификата'
[[ $user =~ ^[a-z_][a-z0-9_-]*$ && $user != root ]] || die 'Нужна непривилегированная учётная запись'
[[ $dir =~ ^/[A-Za-z0-9._/-]+$ && $dir != / && $(realpath -m -- "$dir") == "$dir" && $dir != "$src" ]] || die 'Укажите отдельный абсолютный каталог без символических ссылок'
[[ -z $cert && -z $key || -f $cert && -f $key && $tls == 1 ]] || die 'Сертификат и ключ указываются вместе'
[[ -x $src/compliance-profile-builder && -f $src/MANIFEST.sha256 ]] || die 'Распакуйте установочный архив либо выполните make package.'
(cd "$src" && sha256sum --check --strict --status MANIFEST.sha256) || die 'Контроль целостности пакета не пройден'
if [[ -f $dir/.cpb-install ]]; then
  echo 'Обновляю существующую установку с её действующими параметрами.'
  upgrade=(--install-dir "$dir")
  if (( no_service )); then upgrade+=(--no-service); fi
  exec "$src/update.sh" "${upgrade[@]}"
fi
if (( EUID != 0 )); then
  (( no_service )) && [[ $user == "$(id -un)" ]] || die 'Для установки службы нужны права root'
fi
if [[ -d $dir && -n $(ls -A -- "$dir") ]]; then
  [[ -f $dir/.cpb-install || -f $dir/backend/app/server.py && -f $dir/install.sh ]] || die 'Каталог занят другой программой'
fi
if (( !no_service )); then command -v systemctl >/dev/null || die 'Не найден systemctl'; fi
if (( tls )); then command -v openssl >/dev/null || die 'Не найден openssl'; fi
managed=0
if ! id "$user" >/dev/null 2>&1; then useradd --system --user-group --no-create-home --shell /usr/sbin/nologin "$user"; managed=1; fi
group=$(id -gn "$user")
if (( EUID == 0 )); then
  # 1.0.0 assigned the installation root to the service account.
  install -d -m 0755 -o root -g root -- "$dir"
else
  install -d -m 0755 -- "$dir"
fi
for sub in data data/projects data/knowledge certs; do [[ ! -L $dir/$sub ]] || die "Символическая ссылка в $sub"; done
stage=$(mktemp -d -- "$dir/.cpb-install-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
install -m 0755 -- "$src/compliance-profile-builder" "$src/install.sh" "$src/uninstall.sh" "$src/update.sh" "$stage/"
install -m 0644 -- "$src/README.md" "$src/AGENTS.md" "$src/SECURITY.md" "$src/THIRD_PARTY_NOTICES.txt" "$src/sbom.cdx.json" "$stage/"
install -d -m 0700 -- "$dir/data" "$dir/data/projects" "$dir/data/knowledge"
if [[ -z $(ls -A -- "$dir/data/projects") && -d $src/data/projects ]]; then cp -R -- "$src/data/projects/." "$dir/data/projects/"; fi
if (( EUID == 0 )); then chown -Rh -- "$user:$group" "$dir/data"; fi
args=(--data-dir "$dir/data" --host "$host" --port "$port")
if (( tls )); then
  install -d -m 0750 -- "$dir/certs"
  [[ ! -L $dir/certs/server.crt && ! -L $dir/certs/server.key ]] || die 'Недопустимая ссылка на ключ или сертификат'
  if [[ -n $cert ]]; then
    install -m 0644 -- "$cert" "$stage/server.crt"; install -m 0640 -- "$key" "$stage/server.key"
  elif [[ ! -f $dir/certs/server.crt || ! -f $dir/certs/server.key ]]; then
    san="DNS:$cn,DNS:localhost,IP:127.0.0.1"
    if [[ $host =~ ^[0-9.]+$ && $host != 0.0.0.0 || $host == *:* && $host != :: ]]; then san="$san,IP:$host"; fi
    if [[ $host == 0.0.0.0 || $host == :: ]]; then
      while read -r address; do san="$san,IP:$address"; done < <(ip -o addr show up scope global | awk '$3=="inet" || $3=="inet6" {sub(/\/.*/, "", $4); print $4}' | sort -u)
    elif [[ $host =~ ^[a-zA-Z0-9.-]+$ && ! $host =~ ^[0-9.]+$ ]]; then
      san="$san,DNS:$host"
    fi
    fqdn=$(hostname -f 2>/dev/null || true)
    if [[ $fqdn =~ ^[A-Za-z0-9.-]+$ ]]; then san="$san,DNS:$fqdn"; fi
    # OpenSSL limits the subject CN to 64 characters. Keep the complete DNS name in SAN.
    if (( ${#cn} > 64 )); then cn=compliance-profile-builder; fi
    openssl req -x509 -newkey rsa:3072 -nodes -sha256 -days "$days" -subj "/CN=$cn" \
      -addext "subjectAltName=$san" -keyout "$stage/server.key" -out "$stage/server.crt"
  fi
  if [[ -f $stage/server.crt ]]; then
    cmp -s <(openssl x509 -in "$stage/server.crt" -pubkey -noout) <(openssl pkey -in "$stage/server.key" -pubout) || die 'Ключ и сертификат не образуют пару'
    openssl x509 -in "$stage/server.crt" -noout >/dev/null
    openssl pkey -in "$stage/server.key" -noout >/dev/null
    mv -fT -- "$stage/server.crt" "$dir/certs/server.crt"; mv -fT -- "$stage/server.key" "$dir/certs/server.key"
  fi
  if (( EUID == 0 )); then chown -- "root:$group" "$dir/certs" "$dir/certs/server.crt" "$dir/certs/server.key"; fi
  chmod 0750 "$dir/certs"; chmod 0640 "$dir/certs/server.key"; chmod 0644 "$dir/certs/server.crt"
  args+=(--cert "$dir/certs/server.crt" --key "$dir/certs/server.key")
fi
for name in compliance-profile-builder install.sh uninstall.sh update.sh README.md AGENTS.md SECURITY.md THIRD_PARTY_NOTICES.txt sbom.cdx.json; do mv -fT -- "$stage/$name" "$dir/$name"; done
if (( managed )); then touch "$stage/managed"; mv -fT -- "$stage/managed" "$dir/.cpb-managed-user"; fi
printf '%s\n' "$user" > "$stage/marker"
chmod 0600 "$stage/marker"
mv -fT -- "$stage/marker" "$dir/.cpb-install"
if (( no_service )); then
  scheme=http; if (( tls )); then scheme=https; fi
  endpoint=$host
  if [[ $host == 0.0.0.0 || $host == :: ]]; then endpoint=$(hostname -f || hostname); fi
  [[ $endpoint != *:* ]] || endpoint="[$endpoint]"
  printf 'Адрес после ручного запуска: %s://%s:%s/\n' "$scheme" "$endpoint" "$port"
  printf 'Запуск от %s: ' "$user"; printf '%q ' "$dir/compliance-profile-builder" "${args[@]}"; echo; exit; fi
unit=compliance-profile-builder.service
cat > "$stage/$unit" <<UNIT
[Unit]
Description=Compliance Profile Builder
After=network.target
[Service]
Type=simple
User=$user
Group=$group
WorkingDirectory=$dir
ExecStart=$dir/compliance-profile-builder ${args[*]}
Restart=on-failure
TimeoutStopSec=195s
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ReadWritePaths=$dir/data
ProtectHome=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
[Install]
WantedBy=multi-user.target
UNIT
if (( port < 1024 )); then sed -i '/^UMask=/a AmbientCapabilities=CAP_NET_BIND_SERVICE\nCapabilityBoundingSet=CAP_NET_BIND_SERVICE' "$stage/$unit"; else sed -i '/^UMask=/a CapabilityBoundingSet=' "$stage/$unit"; fi
install -m 0644 -- "$stage/$unit" "/etc/systemd/system/$unit"
systemctl daemon-reload
systemctl enable "$unit"
systemctl restart "$unit"
systemctl is-active --quiet "$unit"
# Enrol a new installation in socket activation while the service has no users.
"$src/update.sh" --install-dir "$dir"
