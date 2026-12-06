# Onboarding Tour Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Тур с подсветкой элементов при первом запуске на встроенном демо-файле + повторный запуск из шапки.

**Architecture:** Go отдаёт путь к встроенному (`go:embed`) демо-CSV во временном каталоге; фронтенд открывает его обычным `loadFile`. Собственный Svelte-компонент `OnboardingTour` рисует спотлайт и карточку по списку шагов; состояние — в `tourState`.

**Tech Stack:** Go 1.25, Wails v2, Svelte 5 runes, Tailwind v4.

**Spec:** `docs/superpowers/specs/2026-12-06-onboarding-tour-design.md`

## Global Constraints

- Никаких сетевых запросов и внешних библиотек (air-gapped).
- Тур ничего не сохраняет на диск, кроме демо-файла во временном каталоге.
- `localStorage` ключ `dep_app_tour_done`, все обращения в try/catch.
- Версия 1.22.4 → 1.23.0 (`internal/version/version.go`, `frontend/package.json`, `Makefile`).
- Ручные биндинги: метод добавляется в `frontend/src/lib/api/wails.ts`.

## Review Focus

- Пропуск тура на любом шаге (Esc, «Пропустить») — окно сохранения закрыто, демо выгружено, режим восстановлен.
- Повторный запуск при открытом пользовательском файле — подтверждение, отмена ничего не трогает.
- Целевой элемент отсутствует или ещё рендерится — карточка по центру, без падений; ожидание элемента до ~1.5 с.
- Изменение масштаба (Ctrl +/−) и размера окна во время тура — спотлайт пересчитывается.
- Ошибка `PrepareDemoFile`/`InspectFile` — тост с ошибкой, тур продолжает без демо-шагов/закрывается корректно.

---

### Task 1: Демо-файл на бэкенде

**Files:** Create `internal/desktop/demo.go`, `internal/desktop/demo/demo_clients.csv`, `internal/desktop/demo_test.go`; Modify `frontend/src/lib/api/wails.ts`.

**Interfaces:** Produces `func (a *DesktopApp) PrepareDemoFile() (string, error)` → абсолютный путь `<temp>/dep-demo-*/Демо_база_клиентов.csv`; TS `PrepareDemoFile(): Promise<string>`.

- [ ] Тест `TestPrepareDemoFile`: файл существует, имя `Демо_база_клиентов.csv`, содержимое == встроенному, повторный вызов возвращает рабочий путь; `InspectFile` по нему находит ≥ 4 категорий.
- [ ] Реализация через `//go:embed demo/demo_clients.csv` и `os.MkdirTemp`.
- [ ] `go test -mod=vendor ./internal/desktop/...` — PASS.

### Task 2: Тур на фронтенде

**Files:** Create `frontend/src/lib/stores/tourState.svelte.ts`, `frontend/src/lib/tour/steps.ts`, `frontend/src/lib/components/common/OnboardingTour.svelte`; Modify `App.svelte`, `Header.svelte` (кнопка `#btn-open-tour`), `appState.svelte.ts` (`showSaveModal`, `openSaveModal()`, `closeSaveModal()`), `DepersonalizeView.svelte` (использовать appState вместо локального флага), `RestoreView.svelte` (id `restore-workspace` на сетке), `Icon.svelte` (иконка `help`).

**Interfaces:**
- `tourState`: `active`, `index`, `steps`, `start(): Promise<void>`, `next()`, `prev()`, `finish(completed: boolean)`, `shouldAutoStart(): boolean`.
- `TourStep { id; target?: string; title; body; placement?: 'top'|'bottom'|'left'|'right'|'center'; enter?: () => Promise<void> | void }`.

- [ ] Шаги по сценарию из спеки (11 шт.), автозапуск в `onMount` App, если флага нет.
- [ ] `npm --prefix frontend run check` и `build` — без ошибок.

### Task 3: Проверка, документы, сборка

- [ ] Прогон тура в реальном приложении, скриншоты каждого шага.
- [ ] CHANGELOG 1.23.0, USER_GUIDE, ARCHITECTURE, README; бамп версии.
- [ ] `go test -mod=vendor ./...`, `make build-macos`, `make build-windows`.
