# Terox

<img src="gui/build/appicon.png" align="right" width="100" alt="Terox">

**SQL-клиент для шардированных кластеров PostgreSQL.**

Terox выполняет SQL-запрос на одном, нескольких или всех шардах и собирает результаты в одну таблицу.
В нём можно сравнить схемы и планы выполнения, найти причину блокировки и поэтапно раскатить миграцию.

Доступен как Desktop-приложение и интерактивный CLI.

![Go](https://img.shields.io/badge/Go-1.25.6+-00ADD8?logo=go&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-13+-4169E1?logo=postgresql&logoColor=white)
![Platforms](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-555)
[![License](https://img.shields.io/badge/license-MIT-green)](LICENSE)

[Возможности](#возможности) ·
[Установка](#установка) ·
[Конфигурация](#конфигурация) ·
[Миграции](#миграции) ·
[Автоматизация](#автоматизация)

![Terox Desktop](assets/terox-desktop.jpg)

## Один запрос — несколько шардов

Подключения организованы по сервисам, хранилищам и шардам.

```text
shop
├── production
│   ├── shard_0
│   ├── shard_1
│   └── ...
└── staging
    └── shard_0
```

Каждый шард выполняет запрос независимо. Terox добавляет к каждой строке имя шарда,
чтобы было видно, откуда пришли данные.

```sql
select
    item_id,
    status
from items
where item_id in (100, 200);
```

```text
┌─────────┬─────────┬────────┐
│ shard   │ item_id │ status │
├─────────┼─────────┼────────┤
│ shard_0 │ 100     │ paid   │
│ shard_1 │ 200     │ new    │
└─────────┴─────────┴────────┘

(2 rows across 2 shards)
```

Число параллельных запросов задаётся в конфигурации.
Если отдельный шард недоступен, успешные результаты остальных сохраняются,
а ошибки отображаются отдельно.

## Возможности

- Поиск записей на выбранных шардах.
- Сравнение схем, индексов, ограничений и планов выполнения.
- Диагностика блокировок, долгих транзакций и перекоса нагрузки.
- Статический анализ SQL и рекомендации по индексам.
- Поэтапная раскатка миграций с dry-run, canary, batch и resume.
- История и сохранённые запросы с параметрами.
- Экспорт и импорт данных.
- Неинтерактивный режим для скриптов и CI/CD.

Terox поддерживает как шардированные кластеры, так и обычные базы PostgreSQL.
Не требует отдельного сервера или агента.

## Desktop

- Независимые вкладки с параллельным выполнением запросов.
- SQL-редактор с автодополнением, подсветкой и форматированием.
- Просмотр данных и структуры таблиц.
- Фильтрация и сортировка результатов.
- Интерактивное дерево плана выполнения.
- Сравнение результатов запросов между шардами.
- Управление подключениями, наборами шардов и миграциями.

Desktop и CLI используют общее ядро, конфигурацию и сохранённые запросы.

## CLI

Интерактивная консоль с многострочным редактором, автодополнением SQL
и метакомандами для работы с PostgreSQL.

![Terox CLI](assets/cli.png)

### Основные команды

| Команда | Назначение |
|---|---|
| `\s all` | Выбрать все шарды |
| `\find items item_id = 200` | Найти запись на выбранных шардах |
| `\count items` | Подсчитать записи на выбранных шардах |
| `\d items` | Посмотреть структуру таблицы на первом выбранном шарде |
| `\diff items` | Сравнить структуру между шардами |
| `\doctor --all` | Проверить состояние кластера |
| `\activity` | Посмотреть активные сессии |
| `\blockers` | Найти блокирующие запросы |
| `\locks` | Посмотреть блокировки |
| `\longtx` | Найти долгие транзакции |
| `\sizes` | Посмотреть размеры таблиц |
| `\statements --skew` | Найти перекос нагрузки между шардами |
| `\explain --all SELECT ...` | Сравнить планы выполнения |
| `\advise SELECT ...` | Получить рекомендации по индексам |
| `\lint SELECT ...` | Проверить SQL |
| `\export csv result.csv` | Экспортировать результат |
| `\help` | Открыть полный справочник команд |

Если все выбранные шарды ответили без ошибок и запись нашлась только на одном из них,
`\find` автоматически переключается на этот шард.

Команда `\copy` работает с одним шардом. Для импорта (`\copy ... from`) нужно включить запись: `\write on`.

Для `\statements` требуется расширение `pg_stat_statements`.

Подробная справка по любой команде доступна через `\help <command>`.

## Установка

Поддерживаемые платформы:

| Платформа | CLI | Desktop |
|---|:---:|:---:|
| macOS | ✓ | ✓ |
| Windows | ✓ | ✓ |
| Linux | ✓ | ✓ |

Требования:

- Go 1.25.6+
- PostgreSQL 13+
- Для Desktop — Node.js 20.19+ в ветке 20 или 22.12+ и npm

Клонируйте репозиторий:

```bash
git clone https://github.com/nvorobev/terox.git
cd terox
```

### CLI

**macOS / Linux**

```bash
make install
```

Если в каталоге проекта есть `config.yaml`, `make install` также копирует его в
`$XDG_CONFIG_HOME/terox/` (по умолчанию `~/.config/terox/`). Если файлы отличаются,
перед заменой создаётся резервная копия установленного конфига.

Сборка без установки:

```bash
go build -o terox .
./terox
```

**Windows**

```powershell
go build -o terox.exe .
.\terox.exe
```

### Desktop

<details>
<summary><b>macOS</b></summary>

Требуются Xcode Command Line Tools.

```bash
xcode-select --install
```

Сборка и запуск:

```bash
make gui-build
open gui/build/bin/Terox.app
```

Или одной командой:

```bash
make gui-open
```

</details>

<details>
<summary><b>Windows</b></summary>

Требуется Microsoft Edge WebView2 Runtime.

```powershell
npm --prefix gui/frontend ci
npm --prefix gui/frontend run build
go build -trimpath -tags "desktop,production,wv2runtime.download" -ldflags "-H windowsgui" -o terox-desktop.exe ./gui
```

Запуск:

```powershell
.\terox-desktop.exe
```

</details>

<details>
<summary><b>Linux</b></summary>

Установка зависимостей для Debian / Ubuntu:

```bash
sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
```

Сборка и запуск:

```bash
npm --prefix gui/frontend ci
npm --prefix gui/frontend run build
go build -trimpath -tags desktop,production,webkit2_41 -o terox-desktop ./gui
./terox-desktop
```

Для WebKitGTK 4.0 используйте пакет `libwebkit2gtk-4.0-dev`
и уберите тег `webkit2_41` при сборке.

</details>

## Конфигурация

Terox позволяет описать целый кластер с помощью шаблонов имён хостов
и баз данных, не создавая каждое подключение вручную.

Чтобы добавить подключение, запустите интерактивный мастер `terox add`
или создайте `config.yaml` вручную на основе [config.example.yaml](config.example.yaml).

Пример конфигурации для 128 шардов:

```yaml
write_mode_default: false
max_rows: 100

fanout_mode: parallel
fanout_concurrency: 8

query_timeout: 7s
statement_timeout: 5s
lock_timeout: 500ms
migration_timeout: 30m

services:
  shop:
    storages:
      production:
        host_template: pg-shop.example.net
        db_template: shard_{p}
        port: 6432
        user: readonly
        password_env: TEROX_DB_PASSWORD
        count: 128
        sslmode: verify-full
        sslrootcert: system
        prod: true
        migration_role: app_writer
```

Замените параметры подключения на свои и укажите пароль в переменной
окружения `TEROX_DB_PASSWORD`. Роль `app_writer` должна существовать
в PostgreSQL и быть доступна пользователю подключения.

Поддерживаются TLS, клиентские сертификаты, `.pgpass`
и пароли из переменных окружения.

### Шаблоны шардов

| Шаблон | Результат |
|---|---|
| `{p}` | 0, 1, 2, ... |
| `{p1}` | 1, 2, 3, ... |
| `{p:03}` | 000, 001, 002, ... |
| `{p1:03}` | 001, 002, 003, ... |

Для подключения к обычной базе достаточно указать `count: 1`
и имена хоста и базы без шаблонов.

### Расположение конфигурации

Файл ищется в следующем порядке:

1. Путь, указанный через `-c`.
2. Переменная окружения `TEROX_CONFIG`.
3. `config.yaml` в текущем каталоге.
4. `config.yaml` рядом с исполняемым файлом.
5. `~/.config/terox/config.yaml` или `$XDG_CONFIG_HOME/terox/config.yaml`.

Проверка конфигурации:

```bash
terox validate
```

### Запуск

```bash
# Интерактивный выбор подключения
terox

# Все шарды
terox -t shop/production/all

# Один шард
terox -t shop/production/0

# Несколько шардов
terox -t shop/production/0,1,5

# Диапазон шардов
terox -t shop/production/0..15

# Другой файл конфигурации
terox -c ./custom.yaml
```

## Миграции

По умолчанию миграция запускается в режиме dry-run:

```text
\migrate --canary --batch 10 add_column.sql
```

Terox показывает SQL, план раскатки по этапам, потенциально опасные операции
и контрольную сумму файла (SHA-256).

После проверки можно разрешить запись и запустить раскатку:

```text
\write on
\migrate --allowed --canary --batch 10 add_column.sql
```

При таком запуске миграция сначала применяется на одном шарде,
затем на остальных группами по 10 шардов с подтверждением
перехода к следующему этапу.

Чтобы применить именно проверенную версию файла, добавьте перед именем файла
`--expect <SHA-256>` с контрольной суммой из dry-run. Если файл изменился, Terox остановит запуск.

Если раскатка была прервана, после устранения причины её можно продолжить:

```text
\migrate --allowed --resume --batch 10 add_column.sql
```

Для миграций поддерживаются:

- Dry-run и статический анализ SQL.
- Транзакционная обёртка. Если задана `migration_role`, Terox выполняет `SET LOCAL ROLE`.
- `statement_timeout`, `lock_timeout` и клиентский дедлайн.
- Canary-развёртывание и пакетная раскатка.
- Остановка при ошибке и продолжение по локальному журналу.
- Отчёт о результате выполнения для каждого шарда.
- Нетранзакционные операции, включая `CREATE INDEX CONCURRENTLY`.

При нетранзакционных миграциях на production обязателен
`migration_timeout`. Неопределённый результат применения требует
ручной проверки перед повторным запуском.

> Транзакционные миграции атомарны в пределах отдельного шарда,
> но не всего кластера. Terox не заменяет штатную систему миграций приложения.

## Безопасность

- Читающие запросы выполняются в PostgreSQL-транзакциях `READ ONLY`.
- Режим записи по умолчанию отключён.
- При смене сервиса или хранилища режим записи сбрасывается.
- Поддерживается отдельная роль для операций записи.
- Параллелизм запросов ограничивается конфигурацией.
- Соединения создаются по мере необходимости.
- Поддерживаются клиентские и серверные таймауты.
- `DROP DATABASE` запрещён во всех режимах.

При включённом режиме записи обычные SQL-операции выполняются
без дополнительного подтверждения.

Terox не делает произвольный SQL безопасным: права доступа PostgreSQL,
резервное копирование и контроль изменений остаются ответственностью оператора.

## Автоматизация

Terox можно использовать без интерактивного терминала —
в скриптах, Makefile и CI/CD.

**Выполнение запроса:**

```bash
terox query -t shop/production/all \
  --format json \
  "SELECT count(*) FROM items"
```

**Сортировка результатов:**

`ORDER BY` в запросе сортирует строки на каждом шарде отдельно.
Для сортировки общего результата используйте `--order-by`:

```bash
terox query -t shop/production/all \
  --order-by item_id:desc \
  "SELECT item_id, status FROM items WHERE item_id IN (100, 200)"
```

**Агрегация результатов по шардам:**

```bash
terox query -t shop/production/all \
  --mode aggregate \
  "SELECT count(*) FROM items"
```

**Анализ плана выполнения:**

```bash
terox plan -t shop/production/0 \
  "SELECT * FROM items WHERE item_id = 200"
```

**Подготовка плана миграции без подключения к БД:**

```bash
terox migrate -t shop/production/all --canary migration.sql
```

Поддерживаемые форматы вывода: `table`, `json`, `csv`, `envelope`.

Коды завершения команды `query`:

| Код | Результат |
|---|---|
| `0` | Успешное выполнение |
| `1` | Ошибка |
| `2` | Частичный успех, результат неполный |

## Разработка

Ядро и CLI — Go, pgx и Bubble Tea. Desktop — Wails, CodeMirror и Vite.

```bash
make build       # Сборка CLI
make test        # Тесты
make race        # Проверка конкурентного доступа
make lint        # Статический анализ кода
make gui-test    # Тесты Desktop
make regression  # Регрессионное тестирование
```

Для интеграционных и регрессионных тестов необходимы локальные
утилиты PostgreSQL и зависимости Desktop.

## Лицензия

Terox распространяется под лицензией [MIT](LICENSE).