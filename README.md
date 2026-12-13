# Prizma: учебный стенд CALDERA, SPM и Sandcat

Локальный Docker Compose стенд для наблюдения за HTTP трафиком через Squid и SPM.
CALDERA находится в отдельной серверной сети, клиентский контейнер Sandcat — во
внутренней сети. Единственный маршрут для тестового HTTP запроса из клиентской
сети к серверу проходит через прокси.

```mermaid
flowchart LR
    A["Клиентский контейнер<br/>sandcat"] -->|HTTP proxy :3128| P["Squid<br/>proxy"]
    P -->|ICAP запрос и ответ| W["SPM WAF"]
    P -->|HTTP| C["CALDERA<br/>servernet"]
    W --> B["SPM backend и web"]
```

Контейнер Sandcat **не подключается к CALDERA автоматически**. При запуске стенда
он остаётся в режиме ожидания; проверку можно начать вручную после осмотра сети.

## Что понадобится

- Linux с Docker и Docker Compose, `git`, `rsync` и `openssl`.
- Исходники этого проекта в каталоге `Prizma/`.
- Доступ к GitHub при первом запуске: `up.sh` получает исходный SPM из
  `fabriziosalmi/secure-proxy-manager` на ревизии `c800bc5` и применяет
  сохранённый в `lab/spm-capture.patch` патч захвата HTTP. Если соседний
  каталог SPM уже существует, скрипт не перезаписывает его изменения.
- Доступ к базовым Docker образам и пакетам при первой сборке.

Ожидаемое расположение:

```text
dipl/
├── Prizma/
│   ├── lab/up.sh
│   ├── lab.compose.yml
│   ├── caldera/
│   └── sandcat/
└── spm/
    └── secure-proxy-manager/
```

## Запуск

В каталоге `Prizma`:

```sh
./lab/up.sh
```

Скрипт подготовит SPM и контексты сборки, создаст при отсутствии
`../spm/secure-proxy-manager/.env` с демонстрационными учётными данными,
создаст локальные сертификаты CALDERA и Squid, соберёт образы и дождётся
ответа веб сервера.

Вход в SPM для новой установки стенда:

| Поле | Значение |
| --- | --- |
| Адрес | https://127.0.0.1:18443 |
| Логин | `admin` |
| Пароль | `12341234!` |

Эти данные предназначены только для локального стенда. Существующий `.env`
скрипт не перезаписывает: если он создан ранее, пароль может отличаться.

После запуска проверьте состояние:

```sh
docker compose -f lab.compose.yml ps
docker compose -f lab.compose.yml logs --tail=40 proxy waf caldera
```

| Сервис | Адрес на машине | Назначение |
| --- | --- | --- |
| CALDERA | http://127.0.0.1:18888 | Веб интерфейс |
| CALDERA HTTP | http://127.0.0.1:18080 | Страница для проверки GET |
| CALDERA HTTPS | https://127.0.0.1:18444 | Локальный TLS, тестовый сертификат |
| SPM | https://127.0.0.1:18443 | Интерфейс прокси и WAF |

Хостовые порты привязаны к `127.0.0.1`. Учётные записи CALDERA при запуске
с `--insecure` берутся из `caldera/conf/default.yml`; перед публикацией
конфигурацию и учётные записи необходимо заменить.

## Проверка прокси без запуска агента

```sh
docker compose -f lab.compose.yml exec -T sandcat \
  curl -x http://proxy:3128 -i http://198.18.42.2:80/
```

Ожидается HTTP 200 и HTML страницы CALDERA. Compose закрепляет за CALDERA
адрес `198.18.42.2` в сети `servernet`. В `lab/squid.conf` разрешён только
`GET /` по этому IP и порту 80; данные запроса проходят через ICAP WAF.
Если диапазон `198.18.42.0/24` уже занят на другой машине, измените вместе
подсеть и IP в `lab.compose.yml` и ACL `caldera_ip` в `lab/squid.conf`.

## Обновление и остановка

После изменения исходников или конфигурации повторно выполните `./lab/up.sh`.
Проверить синтаксис Squid до пересоздания контейнера:

```sh
docker compose -f lab.compose.yml run --rm --no-deps \
  --entrypoint squid proxy -k parse -f /lab/squid.conf
```

Остановить контейнеры, сохранив Docker тома:

```sh
docker compose -f lab.compose.yml down
```

Не используйте `down -v`, если нужны сохранённые данные CALDERA и SPM.

## Где искать неисправность

- `TCP_DENIED/403` в журнале Squid: проверьте адрес, порт и порядок
  `http_access` в `lab/squid.conf`.
- Страница CALDERA не открывается: проверьте `docker compose -f lab.compose.yml
  logs --tail=80 caldera` и наличие `state/caldera-tls/server.crt`.
- Нет событий WAF: проверьте состояние `waf`, строки `icap_service` в конфиге
  Squid и журналы `proxy` и `waf`.
- Ошибка сборки образа SPM: проверьте расположение соседнего каталога SPM и
  выполните `./lab/up.sh` из `Prizma`.

Файлы `state/caldera-tls/`, `state/proxy-tls/`, `captures/` и локальные
архивы не предназначены для коммита. Сертификаты Squid в предыдущих
ревизиях репозитория были тестовыми; новые установки создают свои.
