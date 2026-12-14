# APS — AI Profile Switcher

TUI-приложение для переключения моделей Claude Code. Профиль — это именованный
набор пяти переменных окружения, которые записываются в `settings.json`.

Управляемые переменные:

- `ANTHROPIC_MODEL`
- `ANTHROPIC_DEFAULT_OPUS_MODEL`
- `ANTHROPIC_DEFAULT_SONNET_MODEL`
- `ANTHROPIC_DEFAULT_HAIKU_MODEL`
- `CLAUDE_CODE_SUBAGENT_MODEL`

Дополнительно профиль задаёт провайдера и пишет в `env`:

- `ANTHROPIC_BASE_URL` — адрес Anthropic-совместимого endpoint;
- `ANTHROPIC_AUTH_TOKEN` — токен провайдера; для локального Ollama — заглушка
  `ollama`, для облачного Ollama — реальный `OLLAMA_API_KEY` (в файл профиля
  токен не попадает);
- удаляет устаревший `ANTHROPIC_API_KEY`, чтобы он не перебивал auth token.

Профили лежат в отдельной папке и не содержат секретов. API-токен хранится
локально: в системном keyring, а при его отсутствии — в файле с правами `0600`
вне папки профилей. Токены хранятся отдельно для каждого провайдера.

## Сборка

```bash
go build -o aps ./cmd/aps
# или
make build
```

Требуется Go 1.26+ и Linux.

## Быстрый старт

```bash
./aps
```

При первом запуске приложение попросит токен провайдера по умолчанию
(OpenCode Go). Без токена можно работать с уже созданными профилями, но каталог
моделей этого провайдера не загрузится. Локальному Ollama токен не нужен,
облачному (`ollama-cloud`) нужен `OLLAMA_API_KEY`.

Если TUI не принимает вставку (SSH, tmux, нестандартный терминал), задайте
токен из shell до запуска:

```bash
./aps token set                          # вставка в prompt без эха
./aps token set --provider deepseek
./aps token set --file ~/token.txt       # прочитать токен из файла
```

Или передайте токен через окружение на один запуск:

```bash
OPENCODE_API_KEY='...' ./aps            # провайдеры opencode*
DEEPSEEK_API_KEY='...' ./aps            # deepseek
OLLAMA_API_KEY='...' ./aps              # ollama-cloud
```

TUI:

- `↑/↓` — выбор профиля;
- `enter` — применить профиль (с подтверждением и diff);
- `n` — новый профиль;
- `e` — редактировать;
- `d` — удалить;
- `r` — обновить каталог моделей;
- `t` — добавить/заменить токен или удалить его (`ctrl+d`); `←/→` — провайдер;
- `s` — настройки: папка профилей, путь к `settings.json`, провайдер по умолчанию;
- `q` — выход.

В редакторе профиля `enter` открывает выбор модели, `←/→` на поле провайдера
переключают провайдера, `ctrl+s` сохраняет, `x` очищает выбранную переменную.

## CLI

```bash
aps list
aps show deepseek
aps apply deepseek
aps apply deepseek --dry-run
aps apply deepseek --yes
aps current
aps current --settings ./.claude/settings.json
aps apply deepseek --settings ./.claude/settings.json
aps models
aps models --provider ollama
aps models --provider ollama-cloud
aps models --refresh --json
aps providers
aps token set
aps token set --provider deepseek
aps token set --provider ollama-cloud
aps token set --file ~/token.txt
aps token status
aps token status --provider ollama
aps token clear
aps config path
aps config get
aps config set profilesDir ~/Sync/claude-profiles
aps config set settingsPath ~/.claude/settings.json
aps config set defaultProvider deepseek
aps import --name current
aps doctor
aps undo
```

`aps current` показывает, какой профиль сейчас применён в `settings.json`.
Сравниваются пять моделей и `ANTHROPIC_BASE_URL`, поэтому профили разных
провайдеров с одинаковыми именами моделей не путаются. Если точного совпадения
нет, выводится ближайший профиль и число совпавших ключей, например
`closest is opencode-glm (5/6)`. В TUI активный профиль помечается `●`,
выбирается при запуске, а в строке состояния отображается его имя.

`aps apply` создаёт backup в `<каталог settings>/backups/settings.<timestamp>.json`
и обновляет только управляемые ключи внутри `env`: пять моделей,
`ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN`; `ANTHROPIC_API_KEY` удаляется.
Остальные настройки, включая top-level `model`, плагины и status line,
остаются нетронутыми.

`aps undo` восстанавливает самый свежий backup.

## Пути

По умолчанию:

| Что | Где |
|---|---|
| Конфиг | `~/.config/aiprofileswitcher/config.json` |
| Профили | `~/.config/aiprofileswitcher/profiles/` |
| Токен (keyring) | системный Secret Service, service `aiprofileswitcher`, по одному на провайдера |
| Токен (fallback) | `~/.config/aiprofileswitcher/credentials.json`, `0600` |
| Кэш моделей | `~/.cache/aiprofileswitcher/models/` |
| settings.json | `~/.claude/settings.json` |

Путь к `settings.json` настраивается. Для проектного файла можно либо изменить
конфиг, либо передать флаг `--settings` разово:

```bash
aps config set settingsPath ./.claude/settings.json
aps apply deepseek --settings ./.claude/settings.json
```

Относительный путь при сохранении приводится к абсолютному. Флаг `--settings`
действует на все команды и на TUI.

## Профиль

Один файл на профиль:

```json
{
  "version": 1,
  "name": "DeepSeek",
  "provider": "deepseek",
  "baseUrl": "https://proxy.example.com/anthropic",
  "models": {
    "ANTHROPIC_MODEL": "deepseek-v4-pro",
    "ANTHROPIC_DEFAULT_OPUS_MODEL": "deepseek-v4-pro",
    "ANTHROPIC_DEFAULT_SONNET_MODEL": "deepseek-flash",
    "ANTHROPIC_DEFAULT_HAIKU_MODEL": "deepseek-flash",
    "CLAUDE_CODE_SUBAGENT_MODEL": "deepseek-flash"
  }
}
```

`baseUrl` необязателен: если он пуст, берётся адрес провайдера из конфига.
Указывайте его, только если нужен прокси или нестандартный endpoint того же
сервиса. Для другого сервиса (например, облачного Ollama вместо локального)
лучше выбрать отдельного провайдера: каталог моделей всегда берётся из
конфига провайдера, а `baseUrl` профиля влияет на применяемый endpoint и на
требование токена.

`ANTHROPIC_MODEL` может быть как моделью провайдера, так и алиасом Claude Code
(`opusplan`, `opus`, `sonnet`, `haiku`).

## Провайдеры

В конфиге по умолчанию:

| ID | Endpoint | Каталог моделей | Токен |
|---|---|---|---|
| `opencode-go` | `https://opencode.ai/inference/anthropic/` | OpenCode `/go/v1/models` | `OPENCODE_API_KEY` |
| `opencode` | `https://opencode.ai/inference/anthropic/` | OpenCode `/v1/models` | `OPENCODE_API_KEY` |
| `deepseek` | `https://api.deepseek.com/anthropic` | `https://api.deepseek.com/models` | `DEEPSEEK_API_KEY` |
| `ollama` | `http://localhost:11434` | `http://localhost:11434/api/tags` | не требуется |
| `ollama-cloud` | `https://ollama.com` | `https://ollama.com/api/tags` | `OLLAMA_API_KEY` |

- OpenCode ожидает префикс модели (`opencode-go/...`), DeepSeek и Ollama —
  без префикса.
- Для локального Ollama (`localhost`, `127.0.0.1`, `::1`) в
  `ANTHROPIC_AUTH_TOKEN` записывается заглушка `ollama`: Claude Code требует
  непустой токен, хотя локальный сервер его не проверяет.
- Для облачного Ollama (`ollama-cloud`, `https://ollama.com`) нужен настоящий
  ключ из `OLLAMA_API_KEY`; он записывается в `ANTHROPIC_AUTH_TOKEN`.
- Правило зависит от адреса в профиле, а не только от id провайдера: если
  локальный провайдер переопределён на `https://ollama.com`, потребуется ключ;
  если облачный — на `localhost`, будет использована заглушка.
- Для DeepSeek и Ollama при выборе моделей по умолчанию показываются только
  chat-модели с поддержкой tools. Для Ollama учитываются `capabilities` из
  каталога, поэтому embedding- и vision-модели без tools отфильтровываются.
- `aps providers` показывает провайдеров, их base URL и наличие токена.
- Каталоги кэшируются на час; `aps models --refresh` обновляет принудительно.

Провайдеры можно менять в `config.json`: `label`, `kind`
(`opencode`/`openai`/`ollama`), `catalogUrl`, `modelPrefix`, `baseUrl`,
`tokenEnv`, `noToken`, `defaultToken`. Новые провайдеры автоматически
добавляются в старый конфиг при загрузке.

## Безопасность

- В папке профилей нет токенов и абсолютных путей.
- Токен не пишется в профили и не выводится целиком.
- `settings.json` записывается атомарно, с backup и сохранением прав.
- Запись защищена advisory-блокировкой.
- `aps doctor` проверяет пути, JSON, токен, доступность API и ищет похожие на
  секреты строки в папке профилей.

## Разработка

```bash
make test
make vet
make build
```

Структура:

```text
cmd/aps/              точка входа
internal/claude/      чтение, патч, backup и undo settings.json
internal/cli/         CLI-команды
internal/config/      локальный конфиг и XDG-пути
internal/profile/     схема и хранение профилей
internal/provider/    клиент каталога моделей и кэш
internal/secret/      keyring + файловый fallback
internal/service/     связка конфига, профилей, токена и settings
internal/tui/         Bubble Tea TUI
```

## Ограничения

- Управляются только перечисленные ключи `env` (пять моделей, base URL, auth
  token, удаление `ANTHROPIC_API_KEY`). Top-level `model` не меняется.
- После применения профиля нужно перезапустить Claude Code или начать новую
  сессию: env читается при старте.
- Профиль привязан к провайдеру: при смене провайдера выберите модели заново —
  идентификаторы у провайдеров разные.
