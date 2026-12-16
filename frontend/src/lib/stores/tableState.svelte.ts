import type { CategoryCount, ColumnMode, PreviewRow } from '../types/domain';

class TableState {
  // Use $state.raw to avoid reactive proxying of large row arrays (thousands of cells)
  previewRows = $state.raw<PreviewRow[]>([]);
  activeSheetIndex = $state<number>(0);
  disabledColumnsBySheet = $state<Record<string, number[]>>({});
  columnModesBySheet = $state<Record<string, Record<number, ColumnMode>>>({});
  freeTextExclusionsBySheet = $state<Record<string, Record<number, string[]>>>({});
  /**
   * Column menu that is open. `table` names the table instance (the inline
   * preview or the expanded one) so only that instance's menu opens; without it
   * the inline preview's menu opens.
   */
  openColumnMenu = $state<{ sheet: string; col: number; table?: string } | null>(null);
  private freeTextCategoriesCache = new Map<string, CategoryCount[]>();
  columnWidths = $state<number[]>([]);
  isBefore = $state<boolean>(false);
  isFullscreen = $state<boolean>(false);
  page = $state<number>(1);
  pageSize = $state<number>(50);
  isLoadingRows = $state<boolean>(false);

  setColumnWidths(widths: number[]): void {
    this.columnWidths = widths;
  }

  setColumnWidth(colIndex: number, width: number): void {
    if (this.columnWidths[colIndex] !== undefined) {
      this.columnWidths[colIndex] = width;
      this.columnWidths = [...this.columnWidths];
    }
  }

  setPreviewRows(rows: PreviewRow[]): void {
    this.previewRows = rows;
  }

  appendPreviewRows(rows: PreviewRow[]): void {
    this.previewRows = [...this.previewRows, ...rows];
  }

  setActiveSheet(index: number): void {
    this.activeSheetIndex = index;
  }

  toggleColumn(sheetName: string, colIndex: number): void {
    const current = this.disabledColumnsBySheet[sheetName] || [];
    const next = current.includes(colIndex)
      ? current.filter((c) => c !== colIndex)
      : [...current, colIndex];

    this.disabledColumnsBySheet = {
      ...this.disabledColumnsBySheet,
      [sheetName]: next
    };
  }

  /** Включает (enabled=true) или исключает из обработки все переданные колонки листа разом. */
  setColumnsEnabled(sheetName: string, colIndexes: number[], enabled: boolean): void {
    const current = this.disabledColumnsBySheet[sheetName] || [];
    const next = enabled
      ? current.filter((c) => !colIndexes.includes(c))
      : [...new Set([...current, ...colIndexes])];

    this.disabledColumnsBySheet = {
      ...this.disabledColumnsBySheet,
      [sheetName]: next
    };
  }

  isColumnDisabled(sheetName: string, colIndex: number): boolean {
    const list = this.disabledColumnsBySheet[sheetName];
    return list ? list.includes(colIndex) : false;
  }

  setColumnMode(sheetName: string, colIndex: number, mode: ColumnMode): void {
    const wasManualFreeText = this.columnModesBySheet[sheetName]?.[colIndex] === 'free_text';
    const currentDisabled = this.disabledColumnsBySheet[sheetName] || [];
    if (mode === 'off') {
      if (!currentDisabled.includes(colIndex)) {
        this.disabledColumnsBySheet = {
          ...this.disabledColumnsBySheet,
          [sheetName]: [...currentDisabled, colIndex]
        };
      }
    } else if (currentDisabled.includes(colIndex)) {
      this.disabledColumnsBySheet = {
        ...this.disabledColumnsBySheet,
        [sheetName]: currentDisabled.filter((c) => c !== colIndex)
      };
    }

    const currentSheetModes = { ...(this.columnModesBySheet[sheetName] || {}) };
    if (mode === 'free_text' || mode === 'hide') {
      currentSheetModes[colIndex] = mode;
      this.columnModesBySheet = {
        ...this.columnModesBySheet,
        [sheetName]: currentSheetModes
      };
    } else if (colIndex in currentSheetModes) {
      delete currentSheetModes[colIndex];
      if (Object.keys(currentSheetModes).length === 0) {
        const nextModes = { ...this.columnModesBySheet };
        delete nextModes[sheetName];
        this.columnModesBySheet = nextModes;
      } else {
        this.columnModesBySheet = {
          ...this.columnModesBySheet,
          [sheetName]: currentSheetModes
        };
      }
    }

    if (mode === 'off' || (wasManualFreeText && mode !== 'free_text')) {
      this.clearFreeTextExclusions(sheetName, colIndex);
    }
  }

  getColumnMode(sheetName: string, colIndex: number): ColumnMode {
    if (this.isColumnDisabled(sheetName, colIndex)) {
      return 'off';
    }
    const manual = this.columnModesBySheet[sheetName]?.[colIndex];
    return manual === 'free_text' || manual === 'hide' ? manual : 'auto';
  }

  hiddenCols(sheetName: string): number[] {
    const sheetModes = this.columnModesBySheet[sheetName];
    if (!sheetModes) return [];
    return Object.entries(sheetModes)
      .filter(([, mode]) => mode === 'hide')
      .map(([col]) => Number(col))
      .sort((a, b) => a - b);
  }

  freeTextCols(sheetName: string): number[] {
    const sheetModes = this.columnModesBySheet[sheetName];
    if (!sheetModes) return [];
    return Object.entries(sheetModes)
      .filter(([, mode]) => mode === 'free_text')
      .map(([col]) => Number(col))
      .sort((a, b) => a - b);
  }

  freeTextExclusions(sheetName: string, colIndex: number): string[] {
    return this.freeTextExclusionsBySheet[sheetName]?.[colIndex] || [];
  }

  freeTextExclusionsForSheet(sheetName: string): Record<number, string[]> {
    return this.freeTextExclusionsBySheet[sheetName] || {};
  }

  toggleFreeTextCategory(sheetName: string, colIndex: number, category: string): void {
    const currentSheet = { ...(this.freeTextExclusionsBySheet[sheetName] || {}) };
    const currentList = currentSheet[colIndex] || [];
    const nextList = currentList.includes(category)
      ? currentList.filter((c) => c !== category)
      : [...currentList, category];

    if (nextList.length === 0) {
      delete currentSheet[colIndex];
    } else {
      currentSheet[colIndex] = nextList;
    }

    if (Object.keys(currentSheet).length === 0) {
      const next = { ...this.freeTextExclusionsBySheet };
      delete next[sheetName];
      this.freeTextExclusionsBySheet = next;
    } else {
      this.freeTextExclusionsBySheet = {
        ...this.freeTextExclusionsBySheet,
        [sheetName]: currentSheet
      };
    }
  }

  clearFreeTextExclusions(sheetName: string, colIndex: number): void {
    const sheetMap = this.freeTextExclusionsBySheet[sheetName];
    if (!sheetMap || !(colIndex in sheetMap)) return;
    const nextSheet = { ...sheetMap };
    delete nextSheet[colIndex];
    if (Object.keys(nextSheet).length === 0) {
      const next = { ...this.freeTextExclusionsBySheet };
      delete next[sheetName];
      this.freeTextExclusionsBySheet = next;
    } else {
      this.freeTextExclusionsBySheet = {
        ...this.freeTextExclusionsBySheet,
        [sheetName]: nextSheet
      };
    }
  }

  setOpenColumnMenu(target: { sheet: string; col: number; table?: string } | null): void {
    this.openColumnMenu = target;
  }

  getCachedFreeTextCategories(filePath: string, sheetName: string, colIndex: number): CategoryCount[] | undefined {
    return this.freeTextCategoriesCache.get(`${filePath}\0${sheetName}\0${colIndex}`);
  }

  setCachedFreeTextCategories(filePath: string, sheetName: string, colIndex: number, cats: CategoryCount[]): void {
    this.freeTextCategoriesCache.set(`${filePath}\0${sheetName}\0${colIndex}`, cats);
  }

  setIsBefore(isBefore: boolean): void {
    this.isBefore = isBefore;
  }

  setIsFullscreen(isFullscreen: boolean): void {
    this.isFullscreen = isFullscreen;
  }

  setPage(page: number): void {
    this.page = page;
  }

  setPageSize(pageSize: number): void {
    this.pageSize = pageSize;
  }

  setIsLoadingRows(isLoading: boolean): void {
    this.isLoadingRows = isLoading;
  }

  reset(): void {
    this.previewRows = [];
    this.activeSheetIndex = 0;
    this.disabledColumnsBySheet = {};
    this.columnModesBySheet = {};
    this.freeTextExclusionsBySheet = {};
    this.openColumnMenu = null;
    this.freeTextCategoriesCache.clear();
    this.columnWidths = [];
    this.isBefore = false;
    this.isFullscreen = false;
    this.page = 1;
    this.pageSize = 50;
    this.isLoadingRows = false;
  }
}

export const tableState = new TableState();
