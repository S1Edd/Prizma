# Prizma: учебный стенд CALDERA, SPM и Sandcat

Все рабочие каталоги находятся внутри `Prizma/`: `caldera/`, `sandcat/`, `spm/secure-proxy-manager/`, `lab/` и `lab.compose.yml`. При первом запуске `up.sh` сам загружает закреплённую версию SPM в `spm/` и применяет изменения из `lab/spm-capture.patch`. Для этого нужны интернет, Docker с Compose, Git, rsync и OpenSSL.

## Как выглядит стенд

```mermaid
flowchart LR
    A["Sandcat<br/>198.18.43.3"] --> P["SPM Squid<br/>198.18.43.2:3128"]
    P --> W["SPM WAF"]
    P --> C["CALDERA<br/>198.18.42.2"]
    W --> B["SPM backend и web"]
```

Sandcat находится только в сети клиента. Squid соединяет сеть клиента `198.18.43.0/24` с сетью CALDERA `198.18.42.0/24`. SPM WAF проверяет трафик через Squid. Веб интерфейсы доступны только с компьютера, на котором запущен Docker.

| Узел | IP внутри Docker | Адрес на компьютере |
| --- | --- | --- |
| Sandcat | `198.18.43.3` | Нет |
| SPM Squid | `198.18.43.2`, `198.18.42.3` | Нет, прокси внутри Docker: `proxy:3128` |
| CALDERA | `198.18.42.2` | [http://127.0.0.1:18888](http://127.0.0.1:18888) |
| CALDERA HTTP/HTTPS | `198.18.42.2:80/443` | `http://127.0.0.1:18080`, `https://127.0.0.1:18444` |
| SPM web | Сеть управления Docker | [https://127.0.0.1:18443](https://127.0.0.1:18443) |

## Запуск

```sh
git clone https://github.com/SIEdd/Prizma.git
cd Prizma
./up.sh
```

При первом запуске скрипт собирает образы, создаёт локальные настройки и запускает контейнеры. Sandcat остаётся выключенным. Повторный запуск: `./up.sh`.

## Запуск Sandcat вручную

Откройте консоль контейнера из каталога `Prizma`:

```sh
docker compose -f lab.compose.yml exec sandcat sh
```

Бинарник находится прямо в корне контейнера. В его консоли запустите агент через внутренний адрес CALDERA и SPM Squid:

```sh
./sandcat -c2 HTTP -server http://caldera-web.test:80 -httpProxyGateway http://proxy:3128 -v
```

`caldera-web.test` разрешается внутри Docker в `198.18.42.2`. Эта команда запускается вручную и не выполняется при `./up.sh`.
