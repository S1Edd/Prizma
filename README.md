# Стенд CALDERA — SPM — Sandcat

Команда для сборки и запуска: `./lab/up.sh` из `~/dipl/Prizma`.

## Состав

- `caldera`: внешний сервер в сети `servernet`, интерфейс на http://127.0.0.1:18888.
- `sandcat`: агент на Alpine в изолированной `clientnet`.
- `waf`, `backend`, `web`: компоненты того же SPM, интерфейс на https://127.0.0.1:18443.



## Проверка

```sh
cd ~/dipl/Prizma
./lab/up.sh
docker compose -f lab.compose.yml ps
docker compose -f lab.compose.yml logs --tail=80 caldera sandcat proxy waf
```

Повторная сборка после изменений в CALDERA, Sandcat или SPM:
`./lab/up.sh`. Остановить стенд без удаления данных:
`docker compose -f lab.compose.yml down`.
