<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { appState } from '../../stores/appState.svelte';
  import { tableState } from '../../stores/tableState.svelte';
  import { zoomState } from '../../stores/zoomState.svelte';
  import { GetSheetRowsWithOptions } from '../../api/wails';
  import type { ColumnTextHint, EntityInfo, PreviewRow } from '../../types/domain';
  import { formatCategoryList, splitTokens } from '../../utils/tokens';
  import { formatHintCount } from '../../utils/textHints';
  import Modal from '../ui/Modal.svelte';
  import Icon from '../ui/Icon.svelte';
  import BeforeAfterToggle from '../ui/BeforeAfterToggle.svelte';
  import ColumnModeMenu from './ColumnModeMenu.svelte';

  let loadAttemptCompleted = $state(false);

  const sheetName = $derived.by(() => {
    const info = appState.currentFileInfo;
    if (info?.sheets && info.sheets.length > 0) {
      return info.sheets[tableState.activeSheetIndex]?.name || '';
    }
    return '';
  });

  const headers = $derived.by<string[]>(() => {
    const info = appState.currentFileInfo;
    if (!info) return [];
    if (info.sheets && info.sheets.length > 0) {
      const activeSheet = info.sheets[tableState.activeSheetIndex];
      return activeSheet?.headers || [];
    }
    return info.headers || [];
  });

  const entities = $derived.by<EntityInfo[]>(() => {
    const info = appState.currentFileInfo;
    if (!info) return [];
    if (info.sheets && info.sheets.length > 0) {
      const activeSheet = info.sheets[tableState.activeSheetIndex];
      return activeSheet?.entities || [];
    }
    return info.entities || [];
  });

  const textHints = $derived.by<ColumnTextHint[]>(() => {
    const info = appState.currentFileInfo;
    if (!info) return [];
    if (info.sheets && info.sheets.length > 0) {
      return info.sheets[tableState.activeSheetIndex]?.textHints || [];
    }
    return info.textHints || [];
  });

  // Hints for the columns still left as opened: once the user picks any mode for a
  // column (text search, off, hide), its hint is done.
  const pendingHints = $derived(
    textHints.filter((h) => tableState.getColumnMode(sheetName, h.columnIndex) === 'auto')
  );

  function hintFor(col1Based: number): ColumnTextHint | null {
    return textHints.find((h) => h.columnIndex === col1Based) ?? null;
  }

  function columnTitle(col1Based: number): string {
    const h = headers[col1Based - 1];
    return h && h.trim() ? h : `Колонка ${col1Based}`;
  }

  function enableTextSearch(cols: number[]) {
    for (const col of cols) {
      tableState.setColumnMode(sheetName, col, 'free_text');
    }
  }

  const disabledCols = $derived<number[]>(
    tableState.disabledColumnsBySheet[sheetName] || []
  );

  const totalRowCount = $derived.by(() => {
    const info = appState.currentFileInfo;
    if (!info) return 0;
    if (info.sheets && info.sheets.length > 0) {
      const activeSheet = info.sheets[tableState.activeSheetIndex];
      return activeSheet?.rowCount || 0;
    }
    return info.rowCount || 0;
  });

  const mainRows = $derived(tableState.previewRows.slice(0, 10));

  let textMeasureCtx: CanvasRenderingContext2D | null = null;

  function measureTextPx(text: string, font?: string): number {
    if (!text) return 0;
    try {
      if (!textMeasureCtx && typeof document !== 'undefined') {
        const c = document.createElement('canvas');
        textMeasureCtx = c.getContext('2d');
      }
      if (textMeasureCtx) {
        textMeasureCtx.font =
          font || '600 12px -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif';
        return Math.ceil(textMeasureCtx.measureText(String(text)).width);
      }
    } catch {
      // Fallback
    }
    return Math.ceil(String(text).length * 8.8);
  }

  function calculateOptimalColumnWidth(h: string, col1Based: number): number {
    const isPiiCol =
      entities.some((e) => e.columnIndex === col1Based) ||
      textHints.some((h) => h.columnIndex === col1Based);

    // 1. Measure header text width (bold 12px font)
    const headerTextW = measureTextPx(
      h,
      '600 12px -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif'
    );

    // 2. Badge ("ПДн" / "Текст" ~48px, "+" ~28px)
    const badgeW = isPiiCol ? 48 : 28;

    // 3. Spacing: th px-3 (24px) + gap-1.5 (6px) + col-resizer handle (10px) + safety buffer (16px) = 56px
    let maxNeeded = headerTextW + badgeW + 56;

    // 4. Sample preview rows (up to 15 rows)
    const sampleRows = tableState.previewRows.slice(0, 15);
    const cIdx = col1Based - 1;
    for (const row of sampleRows) {
      const vBefore = row.before?.[cIdx] != null ? String(row.before[cIdx]) : '';
      const vAfter = row.after?.[cIdx] != null ? String(row.after[cIdx]) : '';

      if (vBefore) {
        const font = isPiiCol
          ? '400 12px "JetBrains Mono", monospace'
          : '400 13px -apple-system, BlinkMacSystemFont, sans-serif';
        const wBefore = measureTextPx(vBefore, font) + 36;
        if (wBefore > maxNeeded) maxNeeded = wBefore;
      }
      if (vAfter) {
        const font = isPiiCol
          ? '500 12px "JetBrains Mono", monospace'
          : '400 13px -apple-system, BlinkMacSystemFont, sans-serif';
        const wAfter = measureTextPx(vAfter, font) + 36;
        if (wAfter > maxNeeded) maxNeeded = wAfter;
      }
    }

    // Minimum 130px, maximum default 520px
    return Math.min(520, Math.max(130, Math.ceil(maxNeeded)));
  }

  // Auto-calculate column widths whenever headers are available and uninitialized
  $effect(() => {
    if (headers.length > 0) {
      if (tableState.columnWidths.length !== headers.length + 1) {
        const widths = [50]; // Column 0: '#'
        headers.forEach((h, idx) => {
          widths.push(calculateOptimalColumnWidth(h, idx + 1));
        });
        tableState.setColumnWidths(widths);
      }
    }
  });

  const totalTableWidth = $derived.by(() => {
    if (tableState.columnWidths.length === 0) return 0;
    return tableState.columnWidths.reduce((a, b) => a + b, 0);
  });

  let activeResizeCleanup: (() => void) | null = null;

  function initResize(e: MouseEvent, colIndex: number) {
    e.preventDefault();
    e.stopPropagation();

    activeResizeCleanup?.();

    const startX = e.pageX;
    const startWidth = tableState.columnWidths[colIndex] || 180;
    const resizer = e.currentTarget as HTMLElement;
    resizer?.classList.add('resizing');
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';

    function onMouseMove(moveEvent: MouseEvent) {
      const diff = moveEvent.pageX - startX;
      const newWidth = Math.max(30, Math.round(startWidth + diff));
      tableState.setColumnWidth(colIndex, newWidth);
    }

    function cleanupResize() {
      resizer?.classList.remove('resizing');
      document.body.style.cursor = '';
      document.body.style.userSelect = '';
      window.removeEventListener('mousemove', onMouseMove);
      window.removeEventListener('mouseup', cleanupResize);
      if (activeResizeCleanup === cleanupResize) {
        activeResizeCleanup = null;
      }
    }

    activeResizeCleanup = cleanupResize;
    window.addEventListener('mousemove', onMouseMove);
    window.addEventListener('mouseup', cleanupResize);
  }

  // Automatically pre-load rows to fill the viewport when expanded preview opens
  $effect(() => {
    if (tableState.isFullscreen) {
      untrack(() => {
        if (
          !tableState.isLoadingRows &&
          tableState.previewRows.length < 50 &&
          tableState.previewRows.length < totalRowCount &&
          !loadAttemptCompleted
        ) {
          loadMoreRows();
        }
      });
    } else {
      loadAttemptCompleted = false;
    }
  });

  let lastObservedSheet = '';
  let lastObservedFreeTextKey = '';
  let fetchSeq = 0;
  let autoFillTimer: ReturnType<typeof setTimeout> | null = null;

  function clearAutoFillTimer() {
    if (autoFillTimer !== null) {
      clearTimeout(autoFillTimer);
      autoFillTimer = null;
    }
  }

  onDestroy(() => {
    fetchSeq++;
    clearAutoFillTimer();
    activeResizeCleanup?.();
    tableState.setIsLoadingRows(false);
  });

  function buildPreviewStateKey(sheet: string): string {
    const ft = tableState.freeTextCols(sheet).join(',');
    const hidden = tableState.hiddenCols(sheet).join(',');
    const excl = tableState.freeTextExclusionsForSheet(sheet);
    const exclPart = Object.keys(excl)
      .sort((a, b) => Number(a) - Number(b))
      .map((colKey) => `${colKey}:${[...(excl[Number(colKey)] || [])].sort().join('+')}`)
      .join(';');
    // Rows loaded while a column is off carry its original values, so turning it
    // back on must reload them too.
    const off = [...(tableState.disabledColumnsBySheet[sheet] || [])].sort((a, b) => a - b).join(',');
    return `${ft}|${exclPart}|${hidden}|${off}`;
  }

  $effect(() => {
    const currentSheet = sheetName;
    const currentKey = buildPreviewStateKey(currentSheet);
    if (currentSheet !== lastObservedSheet) {
      lastObservedSheet = currentSheet;
      lastObservedFreeTextKey = currentKey;
      fetchSeq++;
      clearAutoFillTimer();
      loadAttemptCompleted = false;
      tableState.setIsLoadingRows(false);
      // Switching sheets restores the inspector's rows, which ignore manual modes/exclusions: reapply them.
      if (currentKey !== '|||' && appState.currentFilePath) {
        untrack(() => {
          refreshPreviewRows();
        });
      }
      return;
    }
    if (currentKey !== lastObservedFreeTextKey) {
      lastObservedFreeTextKey = currentKey;
      if (appState.currentFilePath) {
        untrack(() => {
          refreshPreviewRows();
        });
      }
    }
  });

  async function refreshPreviewRows() {
    const reqPath = appState.currentFilePath;
    if (!reqPath) return;
    const reqSheet = sheetName;
    const seq = ++fetchSeq;
    clearAutoFillTimer();
    // The refresh reloads at most 50 rows, so let infinite scroll fetch the rest again.
    loadAttemptCompleted = false;
    tableState.setIsLoadingRows(false);
    try {
      const count = Math.max(10, Math.min(tableState.previewRows.length, 50));
      const updatedRows = await GetSheetRowsWithOptions(
        reqPath,
        reqSheet,
        0,
        count,
        appState.currentSalt,
        {
          disabledCols,
          freeTextCols: tableState.freeTextCols(reqSheet),
          hiddenCols: tableState.hiddenCols(reqSheet),
          freeTextExclusions: tableState.freeTextExclusionsForSheet(reqSheet)
        }
      );
      if (seq !== fetchSeq || appState.currentFilePath !== reqPath || sheetName !== reqSheet) return;
      if (updatedRows && updatedRows.length > 0) {
        tableState.setPreviewRows(updatedRows);
      }
    } catch (err) {
      if (seq === fetchSeq) {
        console.error('Failed to refresh preview rows:', err);
      }
    }
  }

  async function loadMoreRows() {
    if (tableState.isLoadingRows) return;
    if (tableState.previewRows.length >= totalRowCount) {
      loadAttemptCompleted = true;
      return;
    }
    const reqPath = appState.currentFilePath;
    if (!reqPath) return;
    const reqSheet = sheetName;
    const seq = fetchSeq;

    tableState.setIsLoadingRows(true);
    let noMore = false;
    try {
      const offset = tableState.previewRows.length;
      const limit = 50;
      const newRows = await GetSheetRowsWithOptions(
        reqPath,
        reqSheet,
        offset,
        limit,
        appState.currentSalt,
        {
          disabledCols,
          freeTextCols: tableState.freeTextCols(reqSheet),
          hiddenCols: tableState.hiddenCols(reqSheet),
          freeTextExclusions: tableState.freeTextExclusionsForSheet(reqSheet)
        }
      );
      if (seq !== fetchSeq || appState.currentFilePath !== reqPath || sheetName !== reqSheet) return;
      if (newRows && newRows.length > 0) {
        tableState.appendPreviewRows(newRows);
        if (newRows.length < limit || tableState.previewRows.length >= totalRowCount) {
          noMore = true;
        }

        // Auto-fill until container has scrollable overflow
        if (!noMore && tableState.isFullscreen && tableState.previewRows.length < totalRowCount) {
          clearAutoFillTimer();
          autoFillTimer = setTimeout(() => {
            autoFillTimer = null;
            if (seq !== fetchSeq || appState.currentFilePath !== reqPath || sheetName !== reqSheet) return;
            const container = document.getElementById('modal-table-scroll-container');
            if (container && container.scrollHeight <= container.clientHeight + 100) {
              loadMoreRows();
            }
          }, 60);
        }
      } else {
        noMore = true;
      }
    } catch (err) {
      if (seq === fetchSeq) {
        console.error('Failed to load table rows batch:', err);
        noMore = true;
      }
    } finally {
      if (seq === fetchSeq) {
        tableState.setIsLoadingRows(false);
        if (noMore) {
          loadAttemptCompleted = true;
        }
      }
    }
  }

  function handleModalScroll(e: Event) {
    const target = e.currentTarget as HTMLElement;
    if (!target || tableState.isLoadingRows) return;
    if (target.scrollTop + target.clientHeight >= target.scrollHeight - 350) {
      loadMoreRows();
    }
  }
</script>

{#snippet previewTable(rows: PreviewRow[], tableId: string, headerZ: string)}
  <table
    id={tableId}
    class="resizable-table w-full text-left text-xs border-collapse"
    style={totalTableWidth > 0 ? `width: ${totalTableWidth}px; min-width: 100%;` : 'width: 100%;'}
  >
    <thead class="sticky top-0 {headerZ} bg-white shadow-[0_1px_0_0_#E8E7E3]">
      <tr class="bg-white text-[#78716C] font-mono text-[0.6875rem] whitespace-nowrap">
        <th
          style="width: {tableState.columnWidths[0] || 50}px;"
          class="py-3 px-3 font-normal text-center text-[#A8A29E] bg-[#FAF9F5] border-r border-[#F0EFEB] select-none"
        >
          #
        </th>
        {#each headers as h, idx}
          {@const col1Based = idx + 1}
          {@const detectedEntity = entities.find((e) => e.columnIndex === col1Based)}
          {@const isDisabled = disabledCols.includes(col1Based)}
          {@const title = h && h.trim() ? h : `Колонка ${col1Based}`}
          <th
            data-col={col1Based}
            style="width: {tableState.columnWidths[col1Based] || 180}px;"
            class="py-3 px-3 font-semibold text-[#1C1917] select-none border-r border-[#F0EFEB] bg-white"
          >
            <div class="flex items-center justify-between gap-1.5 w-full min-w-0 overflow-hidden pr-2">
              <span
                class="truncate min-w-0 flex-1 whitespace-nowrap {isDisabled ? 'line-through text-stone-400' : ''} {!h || !h.trim() ? 'text-stone-400 italic font-normal' : ''}"
                {title}
              >
                {title}
              </span>
              <ColumnModeMenu
                {sheetName}
                col={col1Based}
                table={tableId}
                detectedType={detectedEntity?.type ?? null}
                hint={detectedEntity ? null : hintFor(col1Based)}
              />
            </div>
            <div
              class="col-resizer"
              onmousedown={(e) => initResize(e, col1Based)}
              role="button"
              tabindex="-1"
              aria-label="Изменить ширину колонки"
            ></div>
          </th>
        {/each}
      </tr>
    </thead>

    <tbody class="divide-y divide-[#F0EFEB] text-[0.8125rem]">
      {#if rows.length === 0}
        <tr>
          <td colspan={headers.length + 1} class="py-8 text-center text-xs text-[#78716C] font-mono">
            В таблице нет строк данных для отображения
          </td>
        </tr>
      {/if}
      {#each rows as row, i}
        <tr class="hover:bg-[#FAF9F5] transition-colors whitespace-nowrap">
          <td class="py-3 px-3 font-mono text-center text-[#A8A29E] text-xs bg-[#FAF9F5] border-r border-[#F0EFEB] select-none">
            {String(row.index || i + 1).padStart(2, '0')}
          </td>
          {#each headers as _, cIdx}
            {@const col1Based = cIdx + 1}
            {@const detectedEntity = entities.find((e) => e.columnIndex === col1Based)}
            {@const colMode = tableState.getColumnMode(sheetName, col1Based)}
            {@const isPii = Boolean(detectedEntity) || colMode === 'free_text' || colMode === 'hide'}
            {@const isDisabled = disabledCols.includes(col1Based)}
            {@const isFreeText = !isDisabled && (colMode === 'free_text' || (colMode === 'auto' && detectedEntity?.type === 'FREE_TEXT'))}
            {@const origVal = row.before?.[cIdx] ?? ''}
            {@const anonVal = row.after?.[cIdx] ?? origVal}
            {@const value = tableState.isBefore || isDisabled ? origVal : anonVal}
            {@const tone = tableState.isBefore
              ? isPii
                ? isDisabled
                  ? 'text-[#78716C] bg-stone-50/50'
                  : 'font-medium text-rose-700 bg-rose-50/50'
                : 'text-[#57534E]'
              : isDisabled
                ? 'text-[#78716C] bg-stone-50/70 italic'
                : isPii
                  ? isFreeText
                    ? 'text-[#57534E]'
                    : 'font-medium text-[#1C1917] bg-emerald-50/40'
                  : 'text-[#57534E]'}
            <td class="py-3 px-4 text-xs font-mono border-r border-[#F0EFEB] truncate {tone}" title={value}>
              {#if !tableState.isBefore && !isDisabled && isFreeText}
                {#each splitTokens(value) as seg}
                  {#if seg.isToken}
                    <span class="font-medium text-emerald-800 bg-emerald-100/70 rounded px-0.5">{seg.text}</span>
                  {:else}
                    {seg.text}
                  {/if}
                {/each}
              {:else}
                {value}
              {/if}
            </td>
          {/each}
        </tr>
      {/each}
    </tbody>
  </table>
{/snippet}

{#if appState.currentFileInfo && appState.currentFileInfo.fileType === 'table'}
  <div id="table-inspection-box" class="bg-white border border-[#E8E7E3] rounded-lg shadow-2xs hover-sheen flex flex-col overflow-hidden">
    <div class="px-5 py-2.5 border-b border-[#E8E7E3] flex flex-col sm:flex-row sm:items-center justify-between gap-3 bg-[#FAF9F5]">
      <span class="text-xs font-semibold text-[#1C1917]">Предпросмотр</span>

      <div class="flex items-center gap-2.5">
        <BeforeAfterToggle bind:before={() => tableState.isBefore, (v) => tableState.setIsBefore(v)} />
        <button
          id="btn-expand-preview"
          type="button"
          onclick={() => tableState.setIsFullscreen(true)}
          class="h-7 px-3 bg-white hover:bg-[#F5F5F4] border border-[#E8E7E3] hover:border-[#1C1917] text-[#1C1917] text-xs font-semibold rounded-md flex items-center gap-1.5 transition cursor-pointer shadow-xs pressable"
          title="Раскрыть окно предпросмотра таблицы"
        >
          <Icon name="expand" class="w-3.5 h-3.5 text-stone-600 shrink-0" />
          <span>Раскрыть</span>
        </button>
      </div>
    </div>

    {#if pendingHints.length > 0}
      <div
        id="text-hints-banner"
        role="status"
        class="px-5 py-2.5 border-b border-amber-200 bg-amber-50 text-xs text-amber-900 flex flex-col gap-1.5"
      >
        <div class="flex items-start justify-between gap-3">
          <span class="leading-snug">
            {pendingHints.length === 1 ? 'В столбце без распознанного типа найдены ПДн' : 'В столбцах без распознанного типа найдены ПДн'}.
            Такие столбцы не обрабатываются, пока не включён поиск в тексте.
          </span>
          {#if pendingHints.length > 1}
            <button
              type="button"
              onclick={() => enableTextSearch(pendingHints.map((h) => h.columnIndex))}
              class="shrink-0 h-6 px-2.5 bg-white border border-amber-300 hover:border-amber-600 rounded text-[0.6875rem] font-semibold text-amber-900 cursor-pointer pressable"
            >
              Включить «Текст» во всех
            </button>
          {/if}
        </div>
        <ul class="flex flex-col gap-1">
          {#each pendingHints as h (h.columnIndex)}
            <li class="flex items-center justify-between gap-3 min-w-0">
              <span class="min-w-0 truncate" title="{columnTitle(h.columnIndex)}: {formatCategoryList(h.categories)}">
                <span class="font-semibold">«{columnTitle(h.columnIndex)}»</span>
                <span class="font-mono text-[0.6875rem]"> — {formatHintCount(h)}: {formatCategoryList(h.categories)}</span>
              </span>
              <button
                type="button"
                onclick={() => enableTextSearch([h.columnIndex])}
                class="shrink-0 h-6 px-2.5 bg-white border border-amber-300 hover:border-amber-600 rounded text-[0.6875rem] font-semibold text-amber-900 cursor-pointer pressable"
              >
                Включить «Текст»
              </button>
            </li>
          {/each}
        </ul>
      </div>
    {/if}

    <div id="table-scroll-container" class="overflow-x-auto max-h-[28.75rem] overflow-y-auto custom-scrollbar">
      {@render previewTable(mainRows, 'preview-table', 'z-10')}
    </div>
  </div>

  {#if tableState.isFullscreen}
    <Modal
      id="expanded-preview-modal"
      label="Полный предпросмотр таблицы"
      onClose={() => tableState.setIsFullscreen(false)}
      overlayClass="bg-stone-900/60 p-2 sm:p-4"
      class="h-full max-h-full max-w-full overflow-hidden overscroll-contain"
    >
        <div class="px-4 py-2.5 sm:px-5 sm:py-3 border-b border-[#E8E7E3] flex flex-wrap items-center justify-between bg-[#FAF9F5] shrink-0 gap-2 sm:gap-3">
          <div class="flex flex-wrap items-center gap-2 sm:gap-3 min-w-0 flex-1">
            <span class="font-bold text-xs sm:text-sm tracking-tight text-[#1C1917] whitespace-nowrap">
              Полный предпросмотр таблицы
            </span>
            <span
              class="text-xs font-mono font-semibold text-[#1C1917] bg-[#E8E7E3] px-2 py-0.5 rounded max-w-[10rem] sm:max-w-xs md:max-w-md truncate"
              title={appState.currentFileInfo.name}
            >
              {appState.currentFileInfo.name}
            </span>
            <span class="text-xs text-[#78716C] font-mono whitespace-nowrap">
              {sheetName ? `Лист: ${sheetName} ▪ ` : ''}Показано {tableState.previewRows.length.toLocaleString('ru-RU')} из {totalRowCount.toLocaleString('ru-RU')} строк
            </span>
          </div>

          <div class="flex items-center space-x-2 sm:space-x-3 shrink-0 ml-auto">
            <div class="h-7 flex items-center bg-white text-xs font-medium border border-[#E8E7E3] rounded-md overflow-hidden shadow-2xs" id="modal-zoom-controls">
              <button
                type="button"
                onclick={() => zoomState.zoomOut()}
                disabled={zoomState.currentZoom <= zoomState.minZoom}
                class="h-full w-7 flex items-center justify-center hover:bg-[#FAF9F5] text-[#78716C] hover:text-[#1C1917] pressable cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                title="Уменьшить масштаб"
                aria-label="Уменьшить масштаб"
              >
                <Icon name="minus" class="w-3.5 h-3.5" />
              </button>
              <button
                type="button"
                onclick={() => zoomState.resetZoom()}
                class="h-full px-2 flex items-center justify-center font-mono text-[0.6875rem] font-semibold text-[#1C1917] border-x border-[#E8E7E3] hover:bg-[#FAF9F5] pressable cursor-pointer min-w-[2.75rem] text-center"
                title="Сбросить масштаб"
              >
                <span>{Math.round(zoomState.currentZoom * 100)}%</span>
              </button>
              <button
                type="button"
                onclick={() => zoomState.zoomIn()}
                disabled={zoomState.currentZoom >= zoomState.maxZoom}
                class="h-full w-7 flex items-center justify-center hover:bg-[#FAF9F5] text-[#78716C] hover:text-[#1C1917] pressable cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                title="Увеличить масштаб"
                aria-label="Увеличить масштаб"
              >
                <Icon name="plus" class="w-3.5 h-3.5" />
              </button>
            </div>

            <BeforeAfterToggle bind:before={() => tableState.isBefore, (v) => tableState.setIsBefore(v)} />

            <button
              type="button"
              onclick={() => tableState.setIsFullscreen(false)}
              class="h-7 px-3 bg-[#1C1917] hover:bg-[#292524] text-white text-xs font-semibold rounded-md shadow-xs pressable flex items-center gap-1.5 cursor-pointer shrink-0"
            >
              <Icon name="close" class="w-3.5 h-3.5 shrink-0 text-stone-400" />
              <span>Свернуть</span>
              <kbd class="text-[0.625rem] text-[#A8A29E] font-mono ml-0.5 bg-[#292524] px-1 py-0.5 rounded border border-stone-700">Esc</kbd>
            </button>
          </div>
        </div>

        <div
          id="modal-table-scroll-container"
          class="flex-1 min-h-0 w-full overflow-x-auto overflow-y-auto custom-scrollbar overscroll-contain"
          onscroll={handleModalScroll}
        >
          {@render previewTable(tableState.previewRows, 'modal-preview-table', 'z-20')}

          {#if tableState.isLoadingRows}
            <div class="py-3 text-center text-xs text-[#78716C] font-mono bg-[#FAF9F5] border-t border-[#F0EFEB]">
              <span class="inline-flex items-center justify-center mr-2 align-middle">
                <svg class="w-3.5 h-3.5 animate-spin text-stone-500 shrink-0" fill="none" viewBox="0 0 24 24" aria-hidden="true">
                  <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="3"></circle>
                  <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8v8H4z"></path>
                </svg>
              </span>
              <span>Подгрузка следующих строк...</span>
            </div>
          {:else if tableState.previewRows.length < totalRowCount && !loadAttemptCompleted}
            <div class="p-3 text-center border-t border-[#F0EFEB] bg-[#FAF9F5]">
              <button
                type="button"
                onclick={() => {
                  loadAttemptCompleted = false;
                  loadMoreRows();
                }}
                class="px-4 py-1.5 bg-white border border-[#E8E7E3] hover:border-[#1C1917] text-xs font-semibold text-[#1C1917] shadow-xs active:scale-[0.99] transition cursor-pointer"
              >
                Загрузить еще 50 строк
              </button>
            </div>
          {/if}
        </div>

        <div class="px-5 py-2.5 bg-[#FAF9F5] border-t border-[#E8E7E3] text-xs text-[#78716C] flex items-center justify-between font-mono shrink-0">
          <span id="modal-columns-summary">
            {sheetName ? `Лист: ${sheetName} ▪ ` : ''}Колонок: {headers.length} ▪ ПДн: {entities.length}
          </span>
          <span class="text-[#065F46] font-semibold">
            Листайте вниз для динамической подгрузки строк файла
          </span>
        </div>
    </Modal>
  {/if}
{/if}
