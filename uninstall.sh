#!/usr/bin/env bash
set -euo pipefail
dir=/opt/compliance-profile-builder
user=cpbuilder
yes=0
keep=1
while (( $# )); do
  case "$1" in
    --install-dir) dir=$2; shift 2 ;;
    --user) user=$2; shift 2 ;;
    --yes) yes=1; shift ;;
    --keep-data) keep=1; shift ;;
    --purge-data) keep=0; shift ;;
    -h|--help) echo 'uninstall.sh [--install-dir DIR] [--user USER] [--keep-data | --purge-data] [--yes]'; exit ;;
    *) echo "Неизвестный ключ $1" >&2; exit 2 ;;
  esac
done
[[ $dir =~ ^/[A-Za-z0-9._/-]+$ && $dir != / && $(realpath -m -- "$dir") == "$dir" && ! -L $dir/.cpb-install && -f $dir/.cpb-install ]] || { echo 'Не найдена установка Compliance Profile Builder' >&2; exit 1; }
[[ $user != root && $user =~ ^[a-z_][a-z0-9_-]*$ && $(cat -- "$dir/.cpb-install") == "$user" ]] || { echo 'Учётная запись не совпадает' >&2; exit 1; }
exec {lock}<"$dir"
flock -n "$lock" || { echo 'Установка уже обновляется' >&2; exit 1; }
if (( !yes )); then read -r -p "Удалить службу и приложение $dir (сохранение данных: $keep)? [y/N] " answer; [[ $answer == y || $answer == Y ]] || exit 0; fi
unit=/etc/systemd/system/compliance-profile-builder.service
if [[ -f $unit ]] && grep -Fq "ExecStart=$dir/compliance-profile-builder " "$unit"; then
  (( EUID == 0 )) || { echo 'Нужны права root' >&2; exit 1; }
  socket=/etc/systemd/system/compliance-profile-builder.socket
  if [[ -f $socket && ! -L $socket ]] && grep -Fxq -- "# Compliance Profile Builder socket for $dir" "$socket"; then
    systemctl disable --now compliance-profile-builder.socket
    rm -- "$socket"
  fi
  systemctl disable --now compliance-profile-builder.service
  rm -- "$unit"; systemctl daemon-reload
fi
if (( keep )) && [[ -d $dir/data ]]; then
  backup=$(mktemp -d -- "$(dirname -- "$dir")/compliance-profile-builder-data-backup-XXXXXXXX")
  mv -T -- "$dir/data" "$backup/data"
  printf 'Данные проектов и базы знаний сохранены в %s/data\n' "$backup"
fi
managed=0; [[ ! -f $dir/.cpb-managed-user ]] || managed=1
rm -rf --one-file-system -- "$dir"
if (( managed && !keep && EUID == 0 )); then userdel "$user"; fi
