import { CleanupDemoFile, PrepareDemoFile } from '../api/wails';
import { clearCurrentFile, loadFile } from '../services/fileLoader';
import { TOUR_STEPS, type TourScene, type TourStep } from '../tour/steps';
import { appState, type AppMode } from './appState.svelte';
import { tableState } from './tableState.svelte';

const STORAGE_KEY = 'dep_app_tour_done';

function readDone(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === '1';
  } catch {
    return false;
  }
}

function writeDone(): void {
  try {
    localStorage.setItem(STORAGE_KEY, '1');
  } catch (e) {
    console.warn('Не удалось сохранить отметку о прохождении обучения:', e);
  }
}

function cleanupDemoFile(): void {
  CleanupDemoFile().catch((err) => console.warn('Онбординг: не удалось удалить демо-файл', err));
}

class TourState {
  readonly steps: readonly TourStep[] = TOUR_STEPS;
  active = $state(false);
  index = $state(0);
  /** Тур ждёт подтверждения: у пользователя открыт свой файл, и тур его закроет. */
  confirmPending = $state(false);
  /** Идёт подготовка экрана к шагу (загрузка демо и т. п.). */
  busy = $state(false);

  private demoPath = '';
  private demoFailed = false;
  private originalMode: AppMode = 'depersonalize';
  private sceneSeq = 0;
  /** Номер текущего прохождения: асинхронные шаги прошлого прохождения сверяют его и ничего не меняют. */
  private run = 0;

  get step(): TourStep {
    return this.steps[this.index] ?? this.steps[0]!;
  }

  get isFirst(): boolean {
    return this.index === 0;
  }

  get isLast(): boolean {
    return this.index === this.steps.length - 1;
  }

  /** Автозапуск при первом старте программы. */
  shouldAutoStart(): boolean {
    return !this.active && !readDone();
  }

  /**
   * Запуск тура. Во время обезличивания или восстановления тур не начинается: эту операцию
   * нельзя молча прервать. Если открыт пользовательский файл — сначала спрашиваем разрешения его закрыть.
   */
  start(): void {
    if (this.active) return;
    if (appState.isProcessing) {
      appState.showToast('Дождитесь окончания текущей операции, затем откройте обучение', 'warning');
      return;
    }
    this.run++;
    this.originalMode = appState.currentAppMode;
    this.index = 0;
    this.demoFailed = false;
    this.active = true;
    const hasUserFile = !!appState.currentFilePath && appState.currentFilePath !== this.demoPath;
    if (hasUserFile || appState.isFileLoading) {
      this.confirmPending = true;
      return;
    }
    void this.goTo(0);
  }

  /** Пользователь согласился закрыть свой файл ради тура. */
  confirmStart(): void {
    if (!this.confirmPending) return;
    if (appState.isProcessing) {
      appState.showToast('Дождитесь окончания текущей операции, затем откройте обучение', 'warning');
      this.cancelStart();
      return;
    }
    this.confirmPending = false;
    void this.goTo(0);
  }

  /** Пользователь отказался: ничего не меняем, отметку о прохождении не ставим. */
  cancelStart(): void {
    this.run++;
    this.confirmPending = false;
    this.active = false;
  }

  next(): void {
    if (this.busy) return;
    if (this.isLast) {
      this.finish();
      return;
    }
    void this.goTo(this.nextIndex(this.index, 1));
  }

  prev(): void {
    if (this.busy || this.isFirst) return;
    void this.goTo(this.nextIndex(this.index, -1));
  }

  /** Завершение или пропуск тура на любом шаге: убираем демо и возвращаем экран как был. */
  finish(): void {
    if (!this.active) return;
    this.run++;
    this.sceneSeq++;
    this.active = false;
    this.confirmPending = false;
    this.busy = false;
    void this.applyScene('done', this.sceneSeq);
    writeDone();
  }

  // Если демо не открылось, шаги, которым оно нужно, пропускаем.
  private nextIndex(from: number, dir: 1 | -1): number {
    let i = from + dir;
    while (i > 0 && i < this.steps.length - 1 && this.demoFailed && this.needsDemo(this.steps[i]!.scene)) {
      i += dir;
    }
    return Math.max(0, Math.min(this.steps.length - 1, i));
  }

  private needsDemo(scene: TourScene): boolean {
    return scene === 'demo' || scene === 'freetext' || scene === 'save';
  }

  private async goTo(i: number): Promise<void> {
    const seq = ++this.sceneSeq;
    this.busy = true;
    try {
      await this.applyScene(this.steps[i]!.scene, seq);
    } finally {
      if (seq === this.sceneSeq) {
        this.busy = false;
      }
    }
    if (seq !== this.sceneSeq || !this.active) return;
    if (this.demoFailed && this.needsDemo(this.steps[i]!.scene)) {
      // Демо не загрузилось: перескакиваем на ближайший шаг без него.
      void this.goTo(this.nextIndex(i, 1));
      return;
    }
    this.index = i;
  }

  private isDemoOpen(): boolean {
    return !!this.demoPath && appState.currentFilePath === this.demoPath && !!appState.currentFileInfo;
  }

  private async ensureDemo(): Promise<void> {
    if (this.isDemoOpen() || this.demoFailed) return;
    const run = this.run;
    // Тур закрыли, пока готовился демо-файл: убираем то, что успело появиться.
    const abandoned = () => {
      if (run === this.run) return false;
      this.closeDemo();
      return true;
    };
    try {
      this.demoPath = await PrepareDemoFile();
      if (abandoned()) return;
      const ok = await loadFile(this.demoPath);
      if (abandoned()) return;
      if (!ok) throw new Error('демо-файл не открылся');
      appState.hideToast();
    } catch (err) {
      if (abandoned()) return;
      console.warn('Онбординг: демо-файл недоступен', err);
      this.demoFailed = true;
      appState.showToast('Не удалось открыть демо-файл — покажем остальные шаги без него', 'warning');
    }
  }

  /** Закрывает демо (и его незавершённую загрузку) и удаляет временный файл. */
  private closeDemo(): void {
    if (!this.demoPath) return;
    const loadingDemo = appState.isFileLoading && appState.loadingFileName === this.demoPath.split(/[\\/]/).pop();
    if (appState.currentFilePath === this.demoPath || loadingDemo) {
      clearCurrentFile();
    }
    this.demoPath = '';
    cleanupDemoFile();
  }

  private async openFreeTextMenuForTour(seq: number): Promise<void> {
    const info = appState.currentFileInfo;
    if (!info) return;
    const sheetName = info.sheets?.[tableState.activeSheetIndex]?.name || '';
    const entities = info.sheets?.[tableState.activeSheetIndex]?.entities || info.entities || [];
    const headers = info.sheets?.[tableState.activeSheetIndex]?.headers || info.headers || [];
    const ftCol =
      entities.find((e) => e.type === 'FREE_TEXT')?.columnIndex ||
      headers.findIndex((h) => h.trim().toLowerCase().includes('коммент')) + 1 ||
      3;

    // Free-text search is never switched on automatically: the tour turns it on for
    // the comment column the way the user would, from the column menu.
    if (!entities.some((e) => e.type === 'FREE_TEXT' && e.columnIndex === ftCol)) {
      tableState.setColumnMode(sheetName, ftCol, 'free_text');
    }

    const th = document.querySelector<HTMLElement>(`#preview-table th[data-col="${ftCol}"]`);
    th?.scrollIntoView({ inline: 'nearest', block: 'nearest' });

    await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    if (seq !== this.sceneSeq || !this.active) return;

    tableState.setOpenColumnMenu({ sheet: sheetName, col: ftCol });

    const deadline = performance.now() + 1000;
    while (performance.now() < deadline) {
      if (seq !== this.sceneSeq || !this.active) return;
      const box = document.getElementById('freetext-categories');
      if (box && box.querySelector('input[type="checkbox"]')) {
        return;
      }
      await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    }
  }

  private async applyScene(scene: TourScene, seq: number): Promise<void> {
    if (scene !== 'freetext') {
      tableState.setOpenColumnMenu(null);
    }
    switch (scene) {
      case 'start':
        appState.closeSaveModal();
        this.closeDemo();
        // clearCurrentFile отменяет и загрузку, которая ещё не закончилась.
        if (appState.currentFilePath || appState.isFileLoading) clearCurrentFile();
        appState.setMode('depersonalize');
        break;
      case 'demo':
      case 'freetext':
      case 'save':
        appState.setMode('depersonalize');
        await this.ensureDemo();
        if (seq !== this.sceneSeq || !this.active) return;
        if (scene === 'save' && this.isDemoOpen()) {
          appState.openSaveModal();
        } else {
          appState.closeSaveModal();
        }
        if (scene === 'freetext' && this.isDemoOpen()) {
          await this.openFreeTextMenuForTour(seq);
        }
        break;
      case 'restore':
        appState.setMode('restore');
        break;
      case 'done':
        appState.closeSaveModal();
        this.closeDemo();
        appState.setMode(this.originalMode);
        break;
    }
  }
}

export const tourState = new TourState();
