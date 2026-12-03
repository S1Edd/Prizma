# Стенд CALDERA — SPM — Sandcat

Одна команда для сборки и запуска: `./lab/up.sh` из `~/dipl/Prizma`.
Скрипт копирует текущие исходники CALDERA и UI SPM в контекст сборки,
затем запускает `lab.compose.yml`. Исходники в `caldera/`, `sandcat/`
и `../spm/secure-proxy-manager/` остаются на своих местах.
Старые файлы предыдущего стенда перенесены в `~/dipl/Prizma-archive-20261130/`;
прежний Docker том CALDERA сохранён и не используется новым запуском.

## Состав

- `caldera`: внешний сервер в сети `servernet`, интерфейс на http://127.0.0.1:18888.
- `sandcat`: агент на Alpine в изолированной `clientnet`.
- `proxy`: Squid из основного репозитория SPM, доступен агенту как `proxy:3128`.
- `waf`, `backend`, `web`: компоненты того же SPM, интерфейс на https://127.0.0.1:18443.
- Агент и сервер не имеют общей Docker сети. Доступ от агента к CALDERA задаётся через `-httpProxyGateway http://proxy:3128`.
- SPM использует свои `config/`, `data/`, `logs/` и `.env` из `../spm/secure-proxy-manager/`.

Для запуска нужны Docker Compose, rsync и доступ к базовым образам.
Если `prizma-caldera:web` отсутствует, `up.sh` соберёт его из локальной
копии CALDERA. Её собранный интерфейс входит в образ стенда.

## Проверка

```sh
cd ~/dipl/Prizma
./lab/up.sh
docker compose -f lab.compose.yml ps
docker compose -f lab.compose.yml logs --tail=80 caldera sandcat proxy waf
```

Открой CALDERA, выбери агента во вкладке тестов и нажми
«Проверить whoami через все каналы». Следи за пятью статусами, а
причину `no_response` уточняй по `proxy` и `waf` логам SPM.
Без сопоставления записи SPM статус не доказывает блокировку.

Повторная сборка после изменений в CALDERA, Sandcat или SPM:
`./lab/up.sh`. Остановить стенд без удаления данных:
`docker compose -f lab.compose.yml down`.
