#!/usr/bin/env bash
# Install a trusted local Linux AMD64 release without changing user data or the service unit.
set -euo pipefail
umask 077
export LC_ALL=C
name=compliance-profile-builder
dir=/opt/$name
source_dir=$(cd -- "$(dirname -- "$0")" && pwd -P)
archive= digest= action=update manual=0
die() { echo "$*" >&2; exit 1; }
usage() { echo "update.sh [--install-dir DIR] [--archive FILE [--sha256 DIGEST] | --rollback] [--no-service]"; }
while (( $# )); do
  case "$1" in
    --archive|--sha256|--install-dir)
      (( $# >= 2 )) || die "Нет значения для $1"
      case "$1" in --archive) archive=$2 ;; --sha256) digest=$2 ;; --install-dir) dir=$2 ;; esac
      shift 2 ;;
    --rollback) action=rollback; shift ;;
    --no-service) manual=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "Неизвестный аргумент: $1" ;;
  esac
done
[[ $(uname -s)/$(uname -m) == Linux/x86_64 ]] || die 'Требуется Linux AMD64.'
[[ $dir =~ ^/[A-Za-z0-9._/-]+$ && $dir != / && $(realpath -e -- "$dir") == "$dir" ]] || die 'Укажите существующий каталог установки'
[[ -f $dir/.cpb-install && ! -L $dir/.cpb-install && -f $dir/$name && ! -L $dir/$name ]] || die 'Требуется установка Go версии 1.1.0 или новее'
# A privileged updater must not execute from an installation replaceable by the service account.
# 1.1.0 created its marker with shell redirection; it can inherit a host ACL.
# The marker identifies the layout. It is never read or executed by the updater.
for path in "$dir" "$dir/$name"; do
  [[ $(stat -c %u -- "$path") == "$EUID" && $((8#$(stat -c %a -- "$path") & 022)) == 0 ]] || die "Небезопасный владелец или режим: $path ($(stat -c '%u:%g %a' -- "$path"))"
done
if (( EUID == 0 )); then
  parent=$(dirname -- "$dir")
  while [[ $parent != / ]]; do
    [[ $(stat -c %u -- "$parent") == 0 && $((8#$(stat -c %a -- "$parent") & 022)) == 0 ]] || die "Недоверенный родительский каталог: $parent"
    parent=$(dirname -- "$parent")
  done
fi
[[ -z $digest || -n $archive ]] || die '--sha256 требует --archive'
[[ $action != rollback || -z $archive ]] || die '--rollback применяется отдельно'
exec {lock}<"$dir"
flock -n "$lock" || die 'Установка уже обновляется'
state=$dir/.cpb-updates
[[ ! -L $state ]] || die 'Недопустимый каталог обновления'
install -d -m 0700 -- "$state"
work=$(mktemp -d -- "$state/work-XXXXXXXX")
pending=$state/pending
previous=$state/previous
files=("$name" install.sh uninstall.sh update.sh README.md AGENTS.md SECURITY.md THIRD_PARTY_NOTICES.txt sbom.cdx.json)
unit=$name.service
socket=$name.socket
socket_file=/etc/systemd/system/$socket
socket_mark="# Compliance Profile Builder socket for $dir"
armed=0

# Publish one file at a time by rename. The saved transaction covers interruptions between files.
publish_files() {
  local from=$1 f
  for f in "${files[@]}"; do
    if [[ -f $from/$f ]]; then
      cp -p -- "$from/$f" "$work/replacement"
      mv -fT -- "$work/replacement" "$dir/$f"
    else
      rm -f -- "$dir/$f"
    fi
  done
}
managed_socket() { [[ -f $socket_file && ! -L $socket_file ]] && grep -Fxq -- "$socket_mark" "$socket_file"; }
probe() {
  local snap=$1 expected=$2 until=$((SECONDS + 25)) response
  local -a options=(--noproxy '*' --proto '=http,https' --max-time 2 --connect-timeout 1 --silent --fail)
  # Pin the configured TLS public key. Private/self-signed certificates may use an external DNS name.
  if [[ -f $snap/public.pem ]]; then options+=(--insecure --pinnedpubkey "$snap/public.pem"); fi
  while (( SECONDS < until )); do
    if response=$(curl "${options[@]}" -- "$(cat "$snap/url")") && [[ $response == "{\"version\":\"$expected\"}" ]]; then return 0; fi
    sleep .25
  done
  echo "Служба не подтвердила версию $expected на $(cat "$snap/url")" >&2
  return 1
}
restore() {
  local snap=$1 old
  old=$(cat "$snap/version")
  if [[ -f $snap/online && ! -f $snap/had-socket ]]; then
    if managed_socket; then systemctl disable --now "$socket"; fi
    systemctl stop "$unit"
    if managed_socket; then rm -- "$socket_file"; systemctl daemon-reload; fi
  fi
  publish_files "$snap/files"
  sync -f "$dir"
  if [[ -f $snap/online ]]; then
    systemctl reset-failed "$unit"
    systemctl restart "$unit"
    probe "$snap" "$old"
  fi
  echo "Восстановлена версия $old."
}
finish() {
  local result=$? restored
  trap - EXIT INT TERM HUP
  if (( armed )) && [[ -d $pending ]]; then
    echo 'Обновление прервано. Восстанавливаю предыдущую версию.' >&2
    set +e
    (set -e; restore "$pending")
    restored=$?
    if (( restored == 0 )); then rm -rf -- "$pending"; else echo "Восстановление не завершено. Повторите запуск. Копия: $pending" >&2; fi
    result=1
  fi
  rm -rf -- "$work"
  exit "$result"
}
trap finish EXIT
trap 'exit 1' INT TERM HUP

# Offline operations hold the same directory lock as openStore. A live manual server keeps running untouched.
lock_offline() {
  [[ -d $dir/data && ! -L $dir/data ]] || die 'Каталог данных недоступен'
  exec {data_lock}<"$dir/data"
  flock -n "$data_lock" || die 'Остановите экземпляр, запущенный вручную, перед автономным обновлением'
}
if [[ -d $pending ]]; then
  [[ -f $pending/online ]] || lock_offline
  restore "$pending"
  rm -rf -- "$pending"
  [[ -z ${data_lock:-} ]] || exec {data_lock}<&-
  if [[ $action == rollback ]]; then exit 0; fi
fi
if [[ $action == rollback ]]; then
  [[ -d $previous ]] || die 'Предыдущая установка отсутствует'
  [[ -f $previous/online ]] || lock_offline
  mv -T -- "$previous" "$pending"
  restore "$pending"
  rm -rf -- "$pending"
  exit 0
fi

mkdir "$work/new" "$work/snapshot" "$work/snapshot/files"
new=$work/new
snap=$work/snapshot
checksum_for() {
  awk -v member="$2" '$2 == member { value=$1; n++ } END { if (n != 1 || length(value) != 64 || value ~ /[^0-9a-f]/) exit 1; print value }' "$1"
}
if [[ -n $archive ]]; then
  filename=$(basename -- "$archive")
  [[ $filename =~ ^compliance-profile-builder-([0-9]+\.[0-9]+\.[0-9]+)-linux-amd64\.tar\.gz$ ]] || die 'Неверное имя установочного архива'
  target=${BASH_REMATCH[1]}
  if [[ -z $digest ]]; then digest=$(checksum_for "$(dirname -- "$archive")/SHA256SUMS" "$filename") || die 'Рядом с архивом нужен доверенный SHA256SUMS либо --sha256'; fi
  [[ $digest =~ ^[0-9a-fA-F]{64}$ ]] || die 'Неверное значение SHA-256'
  cp -- "$archive" "$work/archive"
  printf '%s  %s\n' "$digest" "$work/archive" | sha256sum --strict --status -c || die 'SHA-256 архива не совпадает'
  # Stream only the explicitly supported members. Archive paths and link entries never become paths on disk.
  prefix=${filename%.tar.gz}
  for f in MANIFEST.sha256 "${files[@]}"; do tar -xOzf "$work/archive" -- "$prefix/$f" > "$new/$f"; done
else
  [[ $source_dir != "$dir" && -f $source_dir/MANIFEST.sha256 ]] || die 'Укажите --archive или запустите update.sh из проверенного распакованного пакета'
  for f in MANIFEST.sha256 "${files[@]}"; do
    [[ -f $source_dir/$f && ! -L $source_dir/$f ]] || die "Недопустимый файл: $f"
    cp -- "$source_dir/$f" "$new/$f"
  done
  target=
fi
for f in "${files[@]}"; do
  sum=$(checksum_for "$new/MANIFEST.sha256" "./$f") || die "В манифесте отсутствует или повторяется $f"
  printf '%s  %s\n' "$sum" "$new/$f" | sha256sum --strict --status -c || die "Не совпадает SHA-256: $f"
  case "$f" in "$name"|*.sh) chmod 0755 "$new/$f" ;; *) chmod 0644 "$new/$f" ;; esac
done
candidate=$("$new/$name" --version 2>&1)
old=$("$dir/$name" --version 2>&1)
for v in "$old" "$candidate"; do [[ $v =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die 'Не удалось прочитать номер версии'; done
[[ -z $target || $target == "$candidate" ]] || die 'Имя архива и версия программы различаются'
[[ $(printf '%s\n' "$old" "$candidate" | sort -V | head -1) == "$old" ]] || die 'Для возврата к предыдущей установке используйте --rollback'
if [[ $old == "$candidate" ]] && ! cmp -s -- "$dir/$name" "$new/$name"; then die 'Под этим номером уже установлен другой бинарный файл'; fi

for f in "${files[@]}"; do
  [[ ! -L $dir/$f ]] || die "Недопустимая ссылка: $f"
  if [[ -f $dir/$f ]]; then cp -p -- "$dir/$f" "$snap/files/$f"; fi
done
printf '%s\n' "$old" > "$snap/version"
fragment=/etc/systemd/system/$unit
if [[ -f $fragment ]] && grep -Fq -- "ExecStart=$dir/$name " "$fragment"; then
  (( !manual && EUID == 0 )) || die 'Для установленной службы запустите обновление от root без --no-service'
  systemctl is-active --quiet "$unit" || die 'Служба остановлена. Для проверяемого переключения запустите её перед обновлением'
  pid=$(systemctl show -p MainPID --value "$unit")
  [[ $pid =~ ^[1-9][0-9]*$ && /proc/$pid/exe -ef $dir/$name ]] || die 'Запущена другая программа или версия'
  mapfile -d '' -t args < "/proc/$pid/cmdline"
  host=127.0.0.1 port=8443 cert=
  for ((i=1; i<${#args[@]}; i++)); do
    option=${args[i]#-}; option=${option#-}
    case "${option%%=*}" in host|port|cert)
      if [[ $option == *=* ]]; then value=${option#*=}; else i=$((i+1)); value=${args[i]}; fi
      case "${option%%=*}" in host) host=$value ;; port) port=$value ;; cert) cert=$value ;; esac ;;
    esac
  done
  [[ $host =~ ^[a-zA-Z0-9.:%_-]+$ && $port =~ ^[0-9]+$ ]] || die 'Некорректный адрес работающей службы'
  # Read the actual listener, including IPv6 dual-stack and resolved hostnames.
  # No name resolution is repeated during the handoff.
  bind=
  for family in 4 6; do
    address=$(ss -H -ltnp "-$family" "sport = :$port" | awk -v owner="pid=$pid," 'index($0, owner) {print $4}')
    [[ -n $address ]] || continue
    [[ -z $bind && $address != *$'\n'* && $address == *":$port" ]] || die 'Нужно одно TCP-гнездо работающей службы'
    bind=${address%:*}
    if [[ $bind == '*' ]]; then
      if [[ $family == 6 ]]; then bind='[::]'; else bind=0.0.0.0; fi
    fi
  done
  [[ -n $bind ]] || die 'Не удалось найти TCP-порт службы через ss'
  connect=$bind
  case $bind in 0.0.0.0) connect=127.0.0.1 ;; '[::]') connect='[::1]' ;; esac
  scheme=http
  if [[ -n $cert ]]; then
    [[ $cert == /* ]] || cert="$(readlink -e "/proc/$pid/cwd")/$cert"
    openssl x509 -in "$cert" -pubkey -noout > "$snap/public.pem"
    scheme=https
  fi
  printf '%s://%s:%s/api/version\n' "$scheme" "$connect" "$port" > "$snap/url"
  touch "$snap/online"
  probe "$snap" "$old" || die 'Работа исходной версии не подтверждена'
  if [[ $(systemctl show -p LoadState --value "$socket") != not-found || -e $socket_file || -L $socket_file ]]; then
    managed_socket && systemctl is-active --quiet "$socket" || die 'Существующий socket unit требует проверки администратора'
    touch "$snap/had-socket"
  fi
else
  lock_offline
fi
if [[ $candidate == "$old" && ( ! -f $snap/online || -f $snap/had-socket ) ]]; then echo "Версия $old уже установлена."; exit 0; fi

sync -f "$work"
mv -T -- "$snap" "$pending"
sync -f "$state"
armed=1
publish_files "$new"
sync -f "$dir"
if [[ -f $pending/online ]]; then
  if [[ ! -f $pending/had-socket ]]; then
    cat > "$work/socket" <<UNIT
$socket_mark
[Unit]
Description=Compliance Profile Builder listening socket
[Socket]
ListenStream=${bind//%/%%}:$port
Accept=no
Backlog=512
[Install]
WantedBy=sockets.target
UNIT
    install -m 0644 -- "$work/socket" "$socket_file"
    systemctl daemon-reload
    systemctl stop "$unit"
    systemctl enable --now "$socket"
    systemctl start "$unit"
  else
    systemctl restart "$unit"
  fi
  probe "$pending" "$candidate"
fi
# Retain the last successful predecessor and replace it only after health verification.
if [[ $candidate == "$old" ]]; then
  mv -T -- "$pending" "$work/enrolled"
else
  if [[ -d $previous ]]; then mv -T "$previous" "$work/discard"; fi
  mv -T -- "$pending" "$previous"
fi
armed=0
sync -f "$state"
echo "Установлена версия $candidate. Данные, сертификаты и параметры запуска сохранены."
