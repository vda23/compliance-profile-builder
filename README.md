# Compliance Profile Builder

Редактор профилей соответствия для Kaspersky Vulnerability Management. Создаёт и проверяет XCCDF/OVAL, импортирует требования из TXT, Markdown, DOCX и ODT, экспортирует профиль в ZIP. Интерфейс доступен на русском и английском языках.

## Установка и обновление 1.2.0

Скачайте один [пакет для Linux AMD64](https://github.com/vda23/compliance-profile-builder/releases/tag/v1.2.0). Нужны работающий systemd и доступ к зависимостям дистрибутива. В закрытом контуре подготовьте их в локальном репозитории. На машине с доступом к GitHub проверьте происхождение файла командой `gh attestation verify ФАЙЛ --repo vda23/compliance-profile-builder`. Для сверки с доверенным `SHA256SUMS` выполните `sha256sum -c --ignore-missing SHA256SUMS` в каталоге загрузки.

При первой установке служба слушает сетевые интерфейсы на **HTTPS 8443**. У редактора нет встроенной аутентификации. Заранее ограничьте доступ к порту доверенной сетью или используйте прокси с аутентификацией.

**Другой порт при первой установке.** Если нужен, например, 9443, выполните перед установкой пакета две команды. Для стандартного порта пропустите этот шаг.

```bash
sudo install -d -m 0755 /etc/compliance-profile-builder
echo 9443 | sudo tee /etc/compliance-profile-builder/port
```

| Система | Установить или обновить |
|---|---|
| Debian / Ubuntu | `sudo apt install ./compliance-profile-builder_1.2.0-2_amd64.deb` |
| Fedora / совместимые с DNF | `sudo dnf install ./compliance-profile-builder-1.2.0-2.x86_64.rpm` |

Установщик запускает службу и выводит адреса редактора. По умолчанию откройте `https://<IP-сервера>:8443/` или `https://<FQDN-сервера>:8443/`. Проверьте DNS на рабочем месте и доверие к сертификату. При первом запуске создаётся самоподписанный сертификат.

**Обновление с 1.2.0-1.** Установите пакет 1.2.0-2 из таблицы и обновите страницу редактора. Внизу страницы появится подпись «Designed by Kaspersky Presales Russia Team · v1.2.0». Поставщик записан в метаданных пакета. В Kaspersky VM проверяйте карточку новой ревизии после синхронизации Агента администрирования.

**Переход с 1.1.2.** Для работающей службы в `/opt/compliance-profile-builder` достаточно команды из таблицы. Пакет сохраняет текущие адрес, порт, режим HTTP/HTTPS, сертификаты, проекты и правки базы знаний. Файл `port` применяется только к новой установке. Для последующих обновлений используйте пакет той же системы. Удаление через `sudo apt remove compliance-profile-builder` или `sudo dnf remove compliance-profile-builder` останавливает службу и сохраняет данные, ключи и настройки в `/opt/compliance-profile-builder` для повторной установки.

## Установка из архива

Для нестандартного каталога, собственного сертификата или привязки к локальному прокси используйте архив. Нужны Bash, GNU coreutils, tar, gzip, curl, iproute2, flock и OpenSSL.

```bash
tar -xzf compliance-profile-builder-1.2.0-linux-amd64.tar.gz
cd compliance-profile-builder-1.2.0-linux-amd64
sudo ./install.sh
```

Параметры первой установки — `--port 9443`, `--host 127.0.0.1`, `--cert server.crt --key server.key`, `--no-tls` (HTTP 8000), `--install-dir /путь`.

Для автономного обновления архивной установки 1.1.x поместите рядом архив, `update.sh` и `SHA256SUMS` из 1.2.0. Добавьте прежний `--install-dir`, если меняли каталог. Ключ `--network` открывает сетевой доступ для службы с локальной привязкой и кратковременно прерывает приём подключений.

```bash
sudo bash ./update.sh --archive ./compliance-profile-builder-1.2.0-linux-amd64.tar.gz
```

При ошибке переключения обновлятор восстанавливает предыдущую версию. Для ручного отката архивной установки выполните `sudo bash /opt/compliance-profile-builder/update.sh --rollback`.

## Диагностика

```bash
systemctl show compliance-profile-builder.socket -p Listen -p ActiveState
systemctl status compliance-profile-builder.service --no-pager
journalctl -u compliance-profile-builder.service -n 40 --no-pager
```

Проверьте `/api/version` и `/` по выведенному адресу с рабочей станции.

[Руководство пользователя](<Руководство пользователя Compliance Profile Builder.pdf>) · [План и результаты тестирования](AGENTS.md) · [Безопасность](SECURITY.md)

## Disclaimer

© Made by Kaspersky Presales Russia Team

Сервис распространяется «as is» без каких-либо гарантий. Перед использованием в продуктивной среде рекомендуется провести тестирование.

Представленные материалы не являются официальными, поэтому есть вероятность, что в определённых случаях техническая поддержка может отказать вам в помощи.

Но вы всегда можете обратиться за помощью к [автору сервиса](https://t.me/vda_23 "автору сервиса").
