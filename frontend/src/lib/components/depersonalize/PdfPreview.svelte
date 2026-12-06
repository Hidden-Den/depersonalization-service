<script lang="ts">
  import { onDestroy } from 'svelte';
  import { appState } from '../../stores/appState.svelte';
  import { tableState } from '../../stores/tableState.svelte';
  import { loadPdf, type PDFDocumentProxy } from '../../utils/pdfWorker';
  import { GetFileBase64 } from '../../api/wails';
  import { cleanWord, findTokenRuns } from '../../utils/pdfTextMatch';
  import BeforeAfterToggle from '../ui/BeforeAfterToggle.svelte';
  import type { DocxTextSnippet, PDFRedactionBox } from '../../types/domain';

  const MAX_PREVIEW_FILE_SIZE = 100 * 1024 * 1024; // 100 MB
  let isBefore = $state(false); // false = Anonymized, true = Original
  let isLoading = $state(false);
  let loadError = $state<string | null>(null);
  let disabledInstanceIds = $state<Set<string>>(new Set());

  let hoveredEntity = $state<{
    type: string;
    original: string;
    anonymized: string;
    isDisabled: boolean;
    x: number;
    y: number;
  } | null>(null);

  interface PageOverlayEntity {
    instanceId: string;
    pageNum: number;
    type: string;
    original: string;
    anonymized: string;
    cssRect: { left: number; top: number; width: number; height: number };
    pdfBox: PDFRedactionBox;
    /** Нормализованное значение из Go, по которому найдена эта область. */
    source: string;
  }

  interface RenderedPageData {
    pageNum: number;
    width: number;
    height: number;
    entities: PageOverlayEntity[];
  }

  let pagesData = $state<RenderedPageData[]>([]);
  let canvasRefs: Record<number, HTMLCanvasElement> = {};

  const fileInfo = $derived(appState.currentFileInfo);
  const disabledCols = $derived<number[]>(tableState.disabledColumnsBySheet[''] || []);
  const disabledCategoryTypes = $derived.by<Set<string>>(() => {
    const set = new Set<string>();
    for (const ent of fileInfo?.entities || []) {
      if (disabledCols.includes(ent.columnIndex) && ent.type) {
        const t = ent.type.toUpperCase();
        set.add(t);
        if (t === 'CARD') set.add('BANK_CARD');
        if (t === 'BANK_CARD') set.add('CARD');
      }
    }
    return set;
  });

  function isCategoryDisabled(type: string): boolean {
    return disabledCategoryTypes.has((type || '').toUpperCase());
  }

  function isEntityDisabled(ent: PageOverlayEntity): boolean {
    return isCategoryDisabled(ent.type) || disabledInstanceIds.has(ent.instanceId);
  }

  const typeLabels: Record<string, string> = {
    FIO: 'ФИО',
    SNILS: 'СНИЛС',
    PASSPORT: 'Паспорт РФ',
    OMS: 'Полис ОМС',
    ID_DOC: 'Документы личности',
    PHONE: 'Телефон',
    INN: 'ИНН',
    OGRNIP: 'ОГРНИП',
    BANK_CARD: 'Банк / Счёт',
    CARD: 'Банковская карта',
    DATE: 'Дата',
    EMAIL: 'Email',
    VEHICLE: 'Транспорт',
    NET_ID: 'IP и MAC',
    ACCOUNT: 'Аккаунты',
    ADDRESS: 'Адрес',
    SPECIAL: 'Особые категории',
    GRADE: 'Грейд',
    EMPLOYEE_ID: 'Табельный номер'
  };

  function getEntityTypeName(type: string): string {
    return typeLabels[type] || type || 'ПДн';
  }

  // Count total detected entities across all pages
  const allDetectedEntities = $derived.by<PageOverlayEntity[]>(() => {
    return pagesData.flatMap((p) => p.entities);
  });

  // Calculate active PDF redaction boxes and keep appState synchronized
  $effect(() => {
    const activeBoxes: PDFRedactionBox[] = [];
    const keepBoxes: PDFRedactionBox[] = [];
    const activeTerms: string[] = [];
    for (const ent of allDetectedEntities) {
      if (isCategoryDisabled(ent.type)) {
        keepBoxes.push({ ...ent.pdfBox, text: ent.original });
      } else if (disabledInstanceIds.has(ent.instanceId)) {
        // Отключённое вхождение: Go не сотрёт его, даже если то же значение
        // включено в другом месте и передаётся строкой.
        keepBoxes.push({ ...ent.pdfBox, text: ent.original });
        // Строку всё равно передаём: если превью не разместило другое вхождение
        // того же значения (например, из-за наложения плашек), Go сотрёт его,
        // а это вхождение сохранит по pdfKeepBoxes.
        if (ent.original && ent.original.trim().length > 1) {
          activeTerms.push(ent.original.trim());
        }
      } else {
        activeBoxes.push({
          ...ent.pdfBox,
          text: ent.original
        });
        if (ent.original && ent.original.trim().length > 1) {
          activeTerms.push(ent.original.trim());
        }
      }
    }
    // Значения, которые Go нашёл, а превью не смогло разместить на странице
    // (другая разбивка текста в pdf.js), передаём строками: при наличии рамок
    // обработчик PDF не ищет ПДн сам, и без этого они остались бы открытыми.
    const located = new Set(allDetectedEntities.map((e) => e.source));
    for (const snip of uniqueSnippets(fileInfo?.textSnippets)) {
      if (!isCategoryDisabled(snip.type) && !located.has(snippetKey(snip))) {
        activeTerms.push(snip.original.trim());
      }
    }
    appState.pdfRedactionBoxes = activeBoxes;
    appState.pdfRedactTerms = activeTerms;
    appState.pdfKeepBoxes = keepBoxes;
  });

  function toggleInstance(ent: PageOverlayEntity) {
    if (isCategoryDisabled(ent.type)) return;
    const next = new Set(disabledInstanceIds);
    if (next.has(ent.instanceId)) {
      next.delete(ent.instanceId);
    } else {
      next.add(ent.instanceId);
    }
    disabledInstanceIds = next;

    if (hoveredEntity) {
      hoveredEntity = {
        ...hoveredEntity,
        isDisabled: next.has(ent.instanceId)
      };
    }
  }

  function handleChipHover(event: MouseEvent, ent: PageOverlayEntity) {
    const target = event.currentTarget as HTMLElement;
    const rect = target.getBoundingClientRect();
    hoveredEntity = {
      type: ent.type,
      original: ent.original,
      anonymized: ent.anonymized,
      isDisabled: isEntityDisabled(ent),
      x: rect.left + rect.width / 2,
      y: rect.top - 8
    };
  }

  function handleChipLeave() {
    hoveredEntity = null;
  }

  function base64ToUint8Array(base64: string): Uint8Array {
    const binary = atob(base64);
    const len = binary.length;
    const bytes = new Uint8Array(len);
    for (let i = 0; i < len; i++) {
      bytes[i] = binary.charCodeAt(i);
    }
    return bytes;
  }

  const BLACKOUT_MARKER = '[ ПДн СКРЫТО ]';

  // PII is detected only in Go (InspectFile → textSnippets). The preview never
  // searches the text itself: it places overlays over the values Go returned.
  // Each distinct value is searched on every page, so a value Go found once is
  // covered wherever else it appears in the document.
  const snippetKey = (snip: DocxTextSnippet) => snip.original?.trim().split(/\s+/).join(' ') ?? '';

  function uniqueSnippets(snippets: DocxTextSnippet[] | undefined): DocxTextSnippet[] {
    const seen = new Set<string>();
    const result: DocxTextSnippet[] = [];
    for (const snip of snippets ?? []) {
      const key = snippetKey(snip);
      if (!key || key.length < 2 || seen.has(key)) continue;
      seen.add(key);
      result.push(snip);
    }
    return result;
  }

  function hasRectOverlap(
    r1: { left: number; top: number; width: number; height: number },
    r2: { left: number; top: number; width: number; height: number }
  ): boolean {
    const xOverlap = Math.max(0, Math.min(r1.left + r1.width, r2.left + r2.width) - Math.max(r1.left, r2.left));
    const yOverlap = Math.max(0, Math.min(r1.top + r1.height, r2.top + r2.height) - Math.max(r1.top, r2.top));
    const overlapArea = xOverlap * yOverlap;
    const minArea = Math.min(r1.width * r1.height, r2.width * r2.height);
    return minArea > 0 && overlapArea / minArea > 0.4;
  }

  let currentLoadingPath = '';
  let activePdfDoc: PDFDocumentProxy | null = null;
  let loadSeq = 0;

  function destroyActivePdf() {
    if (activePdfDoc) {
      const doc = activePdfDoc;
      activePdfDoc = null;
      doc.destroy().catch(() => {});
    }
  }

  function clearCanvasRefs() {
    for (const key of Object.keys(canvasRefs)) {
      delete canvasRefs[Number(key)];
    }
  }

  onDestroy(() => {
    loadSeq++;
    destroyActivePdf();
    clearCanvasRefs();
  });

  $effect(() => {
    const path = fileInfo?.path;
    const isPdf = fileInfo?.fileType === 'pdf';
    if (!path || !isPdf) {
      if (currentLoadingPath !== '') {
        currentLoadingPath = '';
        loadSeq++;
        destroyActivePdf();
        clearCanvasRefs();
        pagesData = [];
      }
      return;
    }
    if (path !== currentLoadingPath) {
      currentLoadingPath = path;
      loadSeq++;
      const seq = loadSeq;
      destroyActivePdf();
      clearCanvasRefs();
      loadPdfDocument(path, seq);
    }
  });

  async function loadPdfDocument(path: string, seq: number) {
    isLoading = true;
    loadError = null;
    pagesData = [];
    disabledInstanceIds = new Set();

    if (fileInfo?.size && fileInfo.size > MAX_PREVIEW_FILE_SIZE) {
      loadError = `Размер файла (${(fileInfo.size / (1024 * 1024)).toFixed(1)} МБ) превышает лимит безопасности 100 МБ для интерактивного предпросмотра`;
      isLoading = false;
      return;
    }

    try {
      const base64Data = await GetFileBase64(path);
      if (seq !== loadSeq) return;
      if (!base64Data) {
        throw new Error('Не удалось прочитать содержимое файла');
      }

      const bytes = base64ToUint8Array(base64Data);
      const pdf = await loadPdf(bytes);
      if (seq !== loadSeq) {
        pdf.destroy().catch(() => {});
        return;
      }
      activePdfDoc = pdf;
      const numPages = pdf.numPages;
      const pagesToRender = numPages;
      const targetScale = 1.35; // Standard desktop reading scale

      const pagesList: RenderedPageData[] = [];
      const goSnippets = uniqueSnippets(fileInfo?.textSnippets);
      let globalCounter = 0;

      for (let pNum = 1; pNum <= pagesToRender; pNum++) {
        if (seq !== loadSeq) return;
        const page = await pdf.getPage(pNum);
        if (seq !== loadSeq) return;
        const viewport = page.getViewport({ scale: targetScale });
        const textContent = await page.getTextContent();
        if (seq !== loadSeq) return;

        // Decompose text content into individual word tokens with accurate sub-item coordinates
        interface WordToken {
          word: string;
          clean: string;
          pdfBox: PDFRedactionBox;
          y: number;
        }

        const tokens: WordToken[] = [];

        for (let i = 0; i < textContent.items.length; i++) {
          const item = textContent.items[i] as any;
          if (!item.str || !item.str.trim()) continue;

          const charW = item.str.length > 0 ? (item.width || 10) / item.str.length : 10;
          const baseH = (item.height || 12) + 4;
          const baseY = item.transform[5] - 2;

          const wordRegex = /\S+/g;
          let match: RegExpExecArray | null;
          while ((match = wordRegex.exec(item.str)) !== null) {
            const rawWord = match[0];
            const startIdx = match.index;
            const endIdx = startIdx + rawWord.length;

            const subX = item.transform[4] + startIdx * charW;
            const subW = Math.max((endIdx - startIdx) * charW, 6);

            const cl = cleanWord(rawWord);
            if (cl.length > 0) {
              tokens.push({
                word: rawWord,
                clean: cl,
                pdfBox: {
                  page: pNum,
                  x: subX,
                  y: baseY,
                  width: subW,
                  height: baseH
                },
                y: item.transform[5]
              });
            }
          }
        }

        // Helper to locate exact PDF & CSS bounding boxes for any phrase/token
        function findBoxesForText(targetText: string): Array<{
          pdfBox: PDFRedactionBox;
          cssRect: { left: number; top: number; width: number; height: number };
          matchedStr: string;
        }> {
          const results: Array<{
            pdfBox: PDFRedactionBox;
            cssRect: { left: number; top: number; width: number; height: number };
            matchedStr: string;
          }> = [];

          for (const [firstIdx, lastIdx] of findTokenRuns(tokens, targetText)) {
            const matched = tokens.slice(firstIdx, lastIdx + 1);

            // Group tokens by line Y coordinate (within 5pt tolerance)
            const lines: WordToken[][] = [];
            for (const tok of matched) {
              const lastLine = lines[lines.length - 1];
              if (lastLine && lastLine.length > 0 && Math.abs(lastLine[0]!.y - tok.y) < 5) {
                lastLine.push(tok);
              } else {
                lines.push([tok]);
              }
            }

            for (const lineTokens of lines) {
              const minX = Math.min(...lineTokens.map((t) => t.pdfBox.x));
              const minY = Math.min(...lineTokens.map((t) => t.pdfBox.y));
              const maxX = Math.max(...lineTokens.map((t) => t.pdfBox.x + t.pdfBox.width));
              const maxY = Math.max(...lineTokens.map((t) => t.pdfBox.y + t.pdfBox.height));

              const viewRect = viewport.convertToViewportRectangle([minX, minY, maxX, maxY]);
              const cssLeft = Math.min(viewRect[0], viewRect[2]);
              const cssTop = Math.min(viewRect[1], viewRect[3]);
              const cssWidth = Math.max(Math.abs(viewRect[2] - viewRect[0]), 8);
              const cssHeight = Math.max(Math.abs(viewRect[3] - viewRect[1]), 12);

              results.push({
                pdfBox: { page: pNum, x: minX, y: minY, width: maxX - minX, height: maxY - minY },
                cssRect: { left: cssLeft, top: cssTop, width: cssWidth, height: cssHeight },
                matchedStr: lineTokens.map((t) => t.word).join(' ')
              });
            }
          }

          return results;
        }

        // Place overlays over the entities Go detected
        const pageEntities: PageOverlayEntity[] = [];

        for (const snip of goSnippets) {
          for (const b of findBoxesForText(snip.original)) {
            if (pageEntities.some((existing) => hasRectOverlap(existing.cssRect, b.cssRect))) continue;
            globalCounter++;
            pageEntities.push({
              instanceId: `${pNum}_${globalCounter}`,
              pageNum: pNum,
              type: snip.type || 'FIO',
              original: b.matchedStr.replace(/[.,:;()\[\]"'\-–—]+$/, '') || snip.original,
              anonymized: BLACKOUT_MARKER,
              cssRect: b.cssRect,
              pdfBox: b.pdfBox,
              source: snippetKey(snip)
            });
          }
        }

        pagesList.push({
          pageNum: pNum,
          width: Math.floor(viewport.width),
          height: Math.floor(viewport.height),
          entities: pageEntities
        });
      }

      if (seq !== loadSeq) return;
      pagesData = pagesList;

      // Render canvases on next animation frame once DOM elements mount
      requestAnimationFrame(async () => {
        try {
          const dpr = window.devicePixelRatio || 1;
          for (let pNum = 1; pNum <= pagesToRender; pNum++) {
            if (seq !== loadSeq) return;
            const canvas = canvasRefs[pNum];
            if (!canvas) continue;

            const page = await pdf.getPage(pNum);
            if (seq !== loadSeq) return;
            const viewport = page.getViewport({ scale: targetScale });

            canvas.width = Math.floor(viewport.width * dpr);
            canvas.height = Math.floor(viewport.height * dpr);
            canvas.style.width = `${Math.floor(viewport.width)}px`;
            canvas.style.height = `${Math.floor(viewport.height)}px`;

            const ctx = canvas.getContext('2d');
            if (ctx) {
              ctx.scale(dpr, dpr);
              await page.render({
                canvasContext: ctx,
                viewport
              }).promise;
            }
          }
        } catch (renderErr) {
          if (seq === loadSeq) {
            console.error('Failed to render PDF canvas:', renderErr);
          }
        }
      });
    } catch (err: any) {
      if (seq === loadSeq) {
        destroyActivePdf();
        console.error('Failed to render PDF with PDF.js:', err);
        loadError = err?.message || 'Ошибка загрузки документа PDF';
      }
    } finally {
      if (seq === loadSeq) {
        isLoading = false;
      }
    }
  }
</script>

{#if fileInfo && fileInfo.fileType === 'pdf'}
  <div
    id="pdf-inspection-box"
    class="bg-white border border-[#E8E7E3] rounded-lg shadow-2xs hover-sheen flex flex-col select-text overflow-hidden"
  >
    <!-- Compact Header Toolbar (Sticky) -->
    <!-- Header Toolbar (Single Row) -->
    <div
      class="px-5 py-2.5 border-b border-[#E8E7E3] flex flex-col sm:flex-row sm:items-center justify-between gap-3 bg-[#FAF9F5] sticky top-0 z-40"
    >
      <!-- Title -->
      <div class="flex items-center space-x-2">
        <span class="text-xs font-semibold text-[#1C1917]">
          Предпросмотр
        </span>
      </div>

      <!-- Controls Right: Before/After Toggle -->
      <div class="flex items-center gap-2.5">
        <BeforeAfterToggle bind:before={isBefore} />
      </div>
    </div>

    <!-- Continuous Scroll Viewport Container -->
    <div
      id="pdf-sheet-viewport"
      class="p-4 sm:p-8 md:p-10 bg-[#EDEBE6] overflow-y-auto max-h-[47.5rem] custom-scrollbar relative flex flex-col items-center gap-6"
    >
      {#if isLoading}
        <div class="flex flex-col items-center justify-center py-24 space-y-3">
          <div class="w-8 h-8 border-3 border-stone-300 border-t-emerald-600 rounded-full animate-spin"></div>
          <span class="text-xs font-mono text-[#78716C]">Рендеринг страниц через Mozilla PDF.js...</span>
        </div>
      {:else if loadError}
        <div class="text-center py-16 px-6 max-w-lg mx-auto bg-white border border-rose-200 p-6 shadow-sm">
          <div class="text-rose-600 font-bold text-sm mb-2">Не удалось отобразить PDF в интерактивном предпросмотре</div>
          <p class="text-xs text-[#78716C] font-mono leading-relaxed mb-3">{loadError}</p>
          {#if fileInfo && fileInfo.size > MAX_PREVIEW_FILE_SIZE}
            <p class="text-[0.6875rem] text-[#A8A29E] leading-relaxed">
              Файлы размером свыше 100 МБ не загружаются в браузерный предпросмотр для предотвращения переполнения оперативной памяти. Обезличивание документа по-прежнему доступно по кнопке внизу.
            </p>
          {/if}
        </div>
      {:else if pagesData.length > 0}
        <!-- Render each page sequentially in continuous scroll -->
        {#each pagesData as page (page.pageNum)}
          <div
            class="pdf-page-sheet relative bg-white shadow-lg border border-[#D5D3CC] transition-shadow hover:shadow-xl"
            style="width: {page.width}px; height: {page.height}px;"
          >
            <!-- Page Number Pill -->
            <div class="absolute top-3 right-3 font-mono text-[0.625rem] text-[#A8A29E] bg-[#FAF9F5] border border-[#E8E7E3] px-2 py-0.5 z-10 pointer-events-none select-none">
              Стр. {page.pageNum} из {pagesData.length}
            </div>

            <!-- Authentic HTML5 Canvas Rendered Pixel-Perfect by PDF.js -->
            <canvas
              bind:this={canvasRefs[page.pageNum]}
              class="block"
            ></canvas>

            <!-- Word-Style Interactive PII Overlay Chips -->
            <div class="absolute inset-0 pointer-events-none">
              {#each page.entities as ent (ent.instanceId)}
                {@const isDisabled = isEntityDisabled(ent)}
                {@const markClass = isDisabled
                  ? 'bg-stone-100/90 text-stone-600 border-dashed border-stone-400 hover:bg-stone-200'
                  : !isBefore
                  ? 'bg-emerald-100/95 text-emerald-950 border-emerald-500 hover:bg-emerald-200 shadow-xs'
                  : 'bg-amber-100/95 text-amber-950 border-amber-500 hover:bg-amber-200 shadow-xs'}

                <button
                  type="button"
                  id="pdf-entity-{ent.instanceId}"
                  onclick={() => toggleInstance(ent)}
                  onmouseenter={(e) => handleChipHover(e, ent)}
                  onmouseleave={handleChipLeave}
                  class="absolute pointer-events-auto px-1 py-0.5 rounded-[2px] border font-mono font-medium text-[0.6875rem] leading-tight cursor-pointer transition-all duration-150 text-left overflow-hidden text-ellipsis whitespace-nowrap {markClass} hover:scale-[1.02]"
                  style="left: {ent.cssRect.left}px; top: {ent.cssRect.top}px; min-width: {ent.cssRect.width}px; height: {ent.cssRect.height}px;"
                >
                  {#if isDisabled}
                    <span class="line-through decoration-stone-500">{ent.original}</span>
                  {:else if !isBefore}
                    {ent.anonymized}
                  {:else}
                    {ent.original}
                  {/if}
                </button>
              {/each}
            </div>
          </div>
        {/each}
      {:else}
        <div class="text-center py-20 text-xs text-[#78716C] font-mono">
          Документ пуст или не содержит страниц для отображения
        </div>
      {/if}

      <!-- Floating Popover / Tooltip on Hover (Word-Style 1-in-1 with TextPreview) -->
      {#if hoveredEntity}
        <div
          class="fixed z-50 pointer-events-none transform -translate-x-1/2 -translate-y-full mb-2 bg-[#1C1917] text-white p-3.5 shadow-2xl border border-stone-700 rounded-none max-w-sm font-sans animate-fade-in"
          style="left: {hoveredEntity.x}px; top: {hoveredEntity.y}px;"
        >
          <div class="flex items-center justify-between gap-2 border-b border-stone-700 pb-2 mb-2 font-mono text-[0.625rem]">
            <div class="flex items-center space-x-1.5">
              <span
                class="px-1.5 py-0.5 {hoveredEntity.isDisabled
                  ? 'bg-stone-800 border border-stone-600 text-stone-400'
                  : 'bg-emerald-950 border border-emerald-600 text-emerald-300'} font-bold uppercase"
              >
                {getEntityTypeName(hoveredEntity.type)}
              </span>
              <span
                class="px-1.5 py-0.5 {hoveredEntity.isDisabled
                  ? 'bg-stone-800 border border-stone-600 text-stone-400'
                  : 'bg-emerald-950 border border-emerald-600 text-emerald-300'} text-[0.5625rem] font-bold"
              >
                {hoveredEntity.isDisabled ? '▫ ОТКЛЮЧЕНО' : '▪ ПДн СКРЫТО'}
              </span>
            </div>
            <span class="text-stone-400 text-[0.625rem]">
              Вымарывание PDF
            </span>
          </div>

          <div class="space-y-1.5 text-xs">
            <div class="flex items-start justify-between gap-2">
              <span class="text-stone-400 font-mono text-[0.6875rem] shrink-0">До:</span>
              <span class="font-mono text-rose-300 text-[0.6875rem] break-all text-right font-medium">
                {hoveredEntity.original}
              </span>
            </div>
            <div class="flex items-start justify-between gap-2">
              <span class="text-stone-400 font-mono text-[0.6875rem] shrink-0">После сокрытия:</span>
              <span class="font-mono {hoveredEntity.isDisabled ? 'text-stone-400 line-through' : 'text-emerald-300'} text-[0.6875rem] break-all text-right font-medium">
                {hoveredEntity.isDisabled ? hoveredEntity.original : hoveredEntity.anonymized}
              </span>
            </div>
          </div>

          <div class="mt-2.5 pt-2 border-t border-stone-800 text-[0.625rem] text-stone-400 font-mono flex items-center gap-1.5">
            <svg class="w-3 h-3 text-stone-400 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
            </svg>
            <span>
              {isCategoryDisabled(hoveredEntity.type)
                ? 'Категория отключена в списке выше'
                : `Кликните для ${hoveredEntity.isDisabled ? 'включения' : 'отключения'} сокрытия`}
            </span>
          </div>
        </div>
      {/if}
    </div>
  </div>
{/if}
