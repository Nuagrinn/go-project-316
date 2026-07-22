### Hexlet tests and linter status:
[![Actions Status](https://github.com/Nuagrinn/go-project-316/actions/workflows/hexlet-check.yml/badge.svg)](https://github.com/Nuagrinn/go-project-316/actions)
[![Go CI](https://github.com/Nuagrinn/go-project-316/actions/workflows/go.yml/badge.svg)](https://github.com/Nuagrinn/go-project-316/actions/workflows/go.yml)

# Hexlet Go Crawler

Консольный парсер сайтов на Go. На первом шаге утилита выполняет HTTP-запрос к переданному URL через подменяемый `*http.Client` и выводит черновой JSON-отчет.

## Требования

- Go 1.22+
- make

## Команды

```bash
make build
```

Собирает исполняемый файл в `bin/hexlet-go-crawler`.

```bash
make test
```

Запускает автоматические тесты.

Тесты также запускаются автоматически в GitHub Actions при push и pull request.

```bash
make run URL=https://example.com
```

Запускает краулер и выводит JSON-отчет в стандартный вывод.

```bash
go run ./cmd/hexlet-go-crawler --help
```

Показывает справку по доступным опциям.

## Пример

```bash
go run ./cmd/hexlet-go-crawler --depth 2 --workers 8 https://example.com
```

## Скорость обхода

Краулер можно замедлить, чтобы не создавать лишнюю нагрузку на сайт.

```bash
go run ./cmd/hexlet-go-crawler --delay 200ms https://example.com
```

`--delay` задает минимальную задержку между соседними HTTP-запросами. Формат совпадает с `time.Duration`: `200ms`, `1s`, `2m`.

```bash
go run ./cmd/hexlet-go-crawler --rps 5 https://example.com
```

`--rps` задает целевое количество запросов в секунду. Например, `--rps 5` означает примерно один запрос каждые `200ms`.

Если одновременно указаны `--delay` и `--rps`, приоритет имеет `--rps`.

В коде этим настройкам соответствуют поля `crawler.Options.Delay` и `crawler.Options.RPS`.

## Повторные попытки

Параметр `--retries` задает максимальное количество дополнительных попыток для одного HTTP-запроса.

```bash
go run ./cmd/hexlet-go-crawler --retries 2 https://example.com
```

При `--retries 2` краулер может выполнить до трех обращений к одному URL: первый запрос и две повторные попытки.

Повтор выполняется только для временных проблем:

- сетевой сбой;
- HTTP `429 Too Many Requests`;
- HTTP `5xx`.

Постоянные клиентские ошибки вроде `404 Not Found` не повторяются. В отчете фиксируется итог последней попытки: успешный ответ снимает ошибку, а последняя ошибка попадает в страницу или `broken_links`.

В коде этой настройке соответствует поле `crawler.Options.Retries`.

## Ассеты

Для каждой успешно загруженной страницы в отчете есть поле `assets`. Сейчас краулер собирает:

- изображения из `<img src="...">` с типом `image`;
- скрипты из `<script src="...">` с типом `script`;
- стили из `<link rel="stylesheet" href="...">` с типом `style`.

Каждый ассет содержит абсолютный URL, тип, HTTP-статус, размер в байтах и текст ошибки. Если сервер вернул `Content-Length`, размер берется из этого заголовка. Если заголовка нет, размер считается по фактически полученному телу ответа.

Повторяющийся ассет с тем же полным URL запрашивается один раз за весь обход, а затем берется из кэша.

## Формат JSON-отчета

Краулер выводит валидный JSON-отчет. У успешных страниц пустые списки выводятся как `[]`, а поле `error` появляется только там, где есть ошибка. Если страницу не удалось загрузить, `broken_links` и `assets` остаются `null`, потому что HTML этой страницы не анализировался.

```json
{
  "root_url": "https://example.com",
  "depth": 1,
  "generated_at": "2024-06-01T12:34:56Z",
  "pages": [
    {
      "url": "https://example.com",
      "depth": 0,
      "http_status": 200,
      "status": "ok",
      "seo": {
        "has_title": true,
        "title": "Example title",
        "has_description": true,
        "description": "Example description",
        "has_h1": true
      },
      "broken_links": [
        {
          "url": "https://example.com/missing",
          "status_code": 404,
          "error": "Not Found"
        }
      ],
      "assets": [
        {
          "url": "https://example.com/static/logo.png",
          "type": "image",
          "status_code": 200,
          "size_bytes": 12345
        }
      ],
      "discovered_at": "2024-06-01T12:34:56Z"
    }
  ]
}
```

Поля верхнего уровня:

- `root_url` — стартовый URL обхода.
- `depth` — выбранная максимальная глубина.
- `generated_at` — время создания отчета в ISO8601/RFC3339.
- `pages` — список проанализированных страниц.

Поля страницы:

- `url` — абсолютный URL страницы.
- `depth` — расстояние от стартового URL.
- `http_status` — HTTP-статус ответа страницы, `0` при сетевой ошибке.
- `status` — `ok` для успешных ответов и `error` для ошибок.
- `error` — текст ошибки; у успешных страниц поле не выводится.
- `seo` — базовые SEO-поля страницы.
- `broken_links` — недоступные ссылки с итоговым статусом или ошибкой.
- `assets` — найденные изображения, скрипты и стили.
- `discovered_at` — время обнаружения страницы в ISO8601/RFC3339.

Флаг `IndentJSON` влияет только на пробелы и переносы строк. Содержание и порядок ключей остаются теми же.

## Глубина обхода

Параметр `--depth` задает, сколько уровней сайта анализировать, начиная со стартовой страницы.

- `--depth 1` анализирует только стартовый URL.
- `--depth 2` добавляет страницы по прямым внутренним ссылкам.
- `--depth 3` добавляет следующий уровень внутренних переходов.

В отчете поле `pages[].depth` показывает расстояние от стартового URL: стартовая страница имеет `depth: 0`, ее дочерние страницы — `depth: 1`.

Краулер обходит только страницы внутри исходного домена. Внешние ссылки проверяются как обычные ссылки и могут попасть в `broken_links`, но не добавляются в список `pages`.

Пример:

```bash
go run ./cmd/hexlet-go-crawler --depth 2 https://example.com
```
