<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { CancelFreeTextCategories, GetFreeTextCategories } from '../../api/wails';
  import { appState } from '../../stores/appState.svelte';
  import { tableState } from '../../stores/tableState.svelte';
  import { tourState } from '../../stores/tourState.svelte';
  import type { CategoryCount, ColumnMode, ColumnTextHint } from '../../types/domain';
  import { COLUMN_TYPE_NAMES, formatCategoryList, sortCategoryCounts } from '../../utils/tokens';
  import { formatHint } from '../../utils/textHints';
  import { portal } from '../../utils/portal';
  import Icon from '../ui/Icon.svelte';

  interface Props {
    sheetName: string;
    col: number;
    /** Table instance the badge belongs to: the inline preview or the expanded one. */
    table?: string;
    detectedType: string | null;
    /** PII found in the sample of this unrecognized column, if any. */
    hint?: ColumnTextHint | null;
  }

  const { sheetName, col, table = 'preview-table', detectedType, hint = null }: Props = $props();

  let triggerWrapEl: HTMLDivElement | undefined = $state();
  let buttonEl: HTMLButtonElement | undefined = $state();
  let menuEl: HTMLDivElement | undefined = $state();
  let menuTop = $state(0);
  let menuLeft = $state(0);
  let categories = $state<CategoryCount[]>([]);
  let loadingCategories = $state(false);
  let categoriesError = $state(false);
  let categoriesLoadedForKey = $state('');

  const open = $derived(
    tableState.openColumnMenu?.sheet === sheetName &&
      tableState.openColumnMenu?.col === col &&
      (tableState.openColumnMenu?.table ?? 'preview-table') === table
  );

  const mode = $derived(tableState.getColumnMode(sheetName, col));
  const isFreeTextActive = $derived(
    mode === 'free_text' || (mode === 'auto' && detectedType === 'FREE_TEXT')
  );
  const isWholeCellActive = $derived(
    mode === 'auto' && detectedType !== null && detectedType !== 'FREE_TEXT'
  );
  const isOff = $derived(mode === 'off');
  const isHidden = $derived(mode === 'hide');
  const hasManualFreeText = $derived(tableState.freeTextCols(sheetName).includes(col));
  // The hint stays while the column is left as it was opened: no mode picked by the user.
  const showHint = $derived(hint !== null && mode === 'auto' && detectedType === null);
  const excludedList = $derived(tableState.freeTextExclusions(sheetName, col));
  const excludedLabels = $derived(formatCategoryList(excludedList));
  const allUnchecked = $derived(
    categories.length > 0 && categories.every((c) => excludedList.includes(c.type))
  );

  const badgeLabel = $derived.by(() => {
    if (isOff) {
      if (detectedType === 'FREE_TEXT' || hasManualFreeText) return 'Текст';
      if (detectedType) return 'ПДн';
      return 'Выкл';
    }
    if (isHidden) return 'Скрыт';
    if (isFreeTextActive) return 'Текст';
    if (isWholeCellActive) return 'ПДн';
    if (showHint) return 'ПДн?';
    return '+';
  });

  const badgeClass = $derived.by(() => {
    if (isOff) {
      return 'text-stone-500 bg-stone-100 border-stone-200 line-through';
    }
    if (isFreeTextActive || isWholeCellActive || isHidden) {
      return 'text-emerald-700 bg-emerald-50 border-emerald-200 font-medium';
    }
    if (showHint) {
      return 'text-amber-800 bg-amber-50 border-amber-300 font-medium hover:border-amber-400';
    }
    return 'text-stone-400 bg-stone-50 border-stone-200 hover:text-stone-600 hover:border-stone-300';
  });

  const badgeTitle = $derived.by(() => {
    if (isOff) return 'Обработка отключена';
    if (isHidden) return 'Скрыть целиком: каждое значение заменяется токеном';
    if (isFreeTextActive) return 'Свободный текст: токены внутри текста';
    if (isWholeCellActive) return `Замена ячейки целиком: ${COLUMN_TYPE_NAMES[detectedType!] || detectedType}`;
    if (showHint && hint) return `${formatHint(hint)}. Столбец не обрабатывается — включите «Искать ПДн в тексте»`;
    return 'Выбрать режим обработки столбца';
  });

  function updatePosition() {
    if (!buttonEl) return;
    const rect = buttonEl.getBoundingClientRect();
    const menuWidth = 240;
    const spaceRight = window.innerWidth - rect.left;
    const left = spaceRight >= menuWidth + 8 ? rect.left : Math.max(8, rect.right - menuWidth);
    // Open upward when there is not enough room below the badge.
    const menuHeight = menuEl?.offsetHeight || 120;
    const below = rect.bottom + 4;
    menuTop =
      below + menuHeight + 8 <= window.innerHeight
        ? below
        : Math.max(8, rect.top - 4 - menuHeight);
    menuLeft = left;
  }

  function menuItems(): HTMLElement[] {
    return menuEl
      ? Array.from(
          menuEl.querySelectorAll<HTMLElement>(
            '[role="menuitemradio"], #freetext-categories input[type="checkbox"]'
          )
        )
      : [];
  }

  function focusItem(index: number) {
    const items = menuItems();
    if (items.length === 0) return;
    items[(index + items.length) % items.length]?.focus();
  }

  function onMenuKeyDown(e: KeyboardEvent) {
    const items = menuItems();
    const current = items.indexOf(document.activeElement as HTMLElement);
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault();
        focusItem(current + 1);
        break;
      case 'ArrowUp':
        e.preventDefault();
        focusItem(current - 1);
        break;
      case 'Home':
        e.preventDefault();
        focusItem(0);
        break;
      case 'End':
        e.preventDefault();
        focusItem(items.length - 1);
        break;
      case 'Tab':
        closeMenu();
        break;
    }
  }

  function closeMenu() {
    if (open) {
      tableState.setOpenColumnMenu(null);
    }
  }

  function toggleMenu(e: MouseEvent) {
    e.stopPropagation();
    if (open) {
      tableState.setOpenColumnMenu(null);
    } else {
      updatePosition();
      tableState.setOpenColumnMenu({ sheet: sheetName, col, table });
    }
  }

  function selectMode(next: ColumnMode) {
    const nextIsFreeText = next === 'free_text' || (next === 'auto' && detectedType === 'FREE_TEXT');
    tableState.setColumnMode(sheetName, col, next);
    if (!nextIsFreeText) {
      tableState.clearFreeTextExclusions(sheetName, col);
    }
    tableState.setOpenColumnMenu(null);
    buttonEl?.focus();
  }

  let wasOpen = false;
  $effect(() => {
    if (!open || !menuEl) {
      wasOpen = false;
      return;
    }
    updatePosition();
    if (!wasOpen) {
      wasOpen = true;
      if (!menuEl.contains(document.activeElement)) {
        const items = menuItems();
        const checked = items.findIndex((el) => el.getAttribute('aria-checked') === 'true');
        focusItem(checked >= 0 ? checked : 0);
      }
    }
  });

  // A toggled category adds or removes the "Не заменяются" line on the column's
  // card above the table, which moves the badge: keep the open menu attached to it.
  $effect(() => {
    void excludedList.length;
    if (!open) return;
    tick().then(() => updatePosition());
  });

  $effect(() => {
    if (!open || !isFreeTextActive) return;
    const filePath = appState.currentFilePath;
    if (!filePath) return;
    const cacheKey = `${filePath}\0${sheetName}\0${col}`;
    const cached = tableState.getCachedFreeTextCategories(filePath, sheetName, col);
    if (cached) {
      categories = cached;
      categoriesLoadedForKey = cacheKey;
      loadingCategories = false;
      categoriesError = false;
      tick().then(() => updatePosition());
      return;
    }
    if (categoriesLoadedForKey === cacheKey && !categoriesError) return;

    let cancelled = false;
    loadingCategories = true;
    categoriesError = false;
    categories = [];
    GetFreeTextCategories(filePath, sheetName, col)
      .then((res) => {
        if (cancelled || appState.currentFilePath !== filePath) return;
        const sorted = sortCategoryCounts(res || []);
        tableState.setCachedFreeTextCategories(filePath, sheetName, col, sorted);
        categories = sorted;
        categoriesLoadedForKey = cacheKey;
        loadingCategories = false;
        tick().then(() => updatePosition());
      })
      .catch((err) => {
        if (cancelled || appState.currentFilePath !== filePath) return;
        console.error('Failed to get free-text categories:', err);
        loadingCategories = false;
        categoriesError = true;
        tick().then(() => updatePosition());
      });

    return () => {
      cancelled = true;
      if (loadingCategories) {
        CancelFreeTextCategories().catch(() => {});
      }
    };
  });

  $effect(() => {
    if (!open) return;

    function onDocMouseDown(e: MouseEvent) {
      const target = e.target as HTMLElement | null;
      if (triggerWrapEl?.contains(target) || menuEl?.contains(target)) return;
      if (target?.closest('#onboarding-tour')) return;
      closeMenu();
    }

    function onDocKeyDown(e: KeyboardEvent) {
      if (e.key === 'Escape') {
        if (untrack(() => tourState.active)) return;
        e.stopPropagation();
        closeMenu();
        buttonEl?.focus();
      }
    }

    function onScrollOrResize(e: Event) {
      // Scrolling the menu's own category list must not close it.
      if (e.target instanceof Node && menuEl?.contains(e.target)) return;
      if (untrack(() => tourState.active)) {
        updatePosition();
        return;
      }
      closeMenu();
    }

    document.addEventListener('mousedown', onDocMouseDown, true);
    document.addEventListener('keydown', onDocKeyDown, true);
    window.addEventListener('scroll', onScrollOrResize, true);
    window.addEventListener('resize', onScrollOrResize);

    return () => {
      document.removeEventListener('mousedown', onDocMouseDown, true);
      document.removeEventListener('keydown', onDocKeyDown, true);
      window.removeEventListener('scroll', onScrollOrResize, true);
      window.removeEventListener('resize', onScrollOrResize);
    };
  });
</script>

<div bind:this={triggerWrapEl} class="flex items-center gap-1 shrink-0">
  <button
    bind:this={buttonEl}
    type="button"
    onclick={toggleMenu}
    title={badgeTitle}
    aria-label={badgeTitle}
    aria-haspopup="menu"
    aria-expanded={open}
    class="shrink-0 cursor-pointer text-[0.625rem] px-1.5 py-0.5 rounded font-mono border transition-colors {badgeClass}"
  >
    {badgeLabel}
  </button>

  {#if isFreeTextActive && excludedList.length > 0}
    <button
      type="button"
      onclick={toggleMenu}
      title="Не заменяются: {excludedLabels}"
      aria-label="Не заменяются: {excludedLabels}"
      aria-haspopup="menu"
      aria-expanded={open}
      class="shrink-0 cursor-pointer inline-flex items-center gap-0.5 text-[0.625rem] px-1 py-0.5 rounded font-mono border text-amber-700 bg-amber-50 border-amber-200 hover:border-amber-300 transition-colors"
    >
      <Icon name="eye-off" class="w-3 h-3 shrink-0" />
      <span>{excludedList.length}</span>
    </button>
  {/if}
</div>

{#if open}
  <div
    bind:this={menuEl}
    use:portal
    role="menu"
    tabindex="-1"
    aria-label="Режим обработки столбца"
    onkeydown={onMenuKeyDown}
    style="top: {menuTop}px; left: {menuLeft}px;"
    class="fixed z-50 w-60 bg-white border border-[#E8E7E3] rounded-lg shadow-lg py-1 text-xs text-[#1C1917] font-sans font-normal whitespace-normal"
  >
    <button
      type="button"
      role="menuitemradio"
      aria-checked={isOff || (mode === 'auto' && detectedType === null)}
      onclick={() => selectMode('off')}
      class="w-full px-3 py-1.5 text-left flex items-center justify-between gap-2 hover:bg-[#FAF9F5] cursor-pointer"
    >
      <span>Не обрабатывать</span>
      {#if isOff || (mode === 'auto' && detectedType === null)}
        <Icon name="check" class="w-3.5 h-3.5 text-emerald-600 shrink-0" strokeWidth={2.5} />
      {/if}
    </button>

    {#if detectedType !== null && detectedType !== 'FREE_TEXT'}
      <button
        type="button"
        role="menuitemradio"
        aria-checked={isWholeCellActive}
        onclick={() => selectMode('auto')}
        class="w-full px-3 py-1.5 text-left flex items-center justify-between gap-2 hover:bg-[#FAF9F5] cursor-pointer"
      >
        <span class="truncate">Заменять ячейку целиком · {COLUMN_TYPE_NAMES[detectedType] || detectedType}</span>
        {#if isWholeCellActive}
          <Icon name="check" class="w-3.5 h-3.5 text-emerald-600 shrink-0" strokeWidth={2.5} />
        {/if}
      </button>
    {/if}

    {#if showHint && hint}
      <div
        id="column-text-hint"
        class="mx-2.5 my-1 px-2 py-1.5 rounded bg-amber-50 border border-amber-200 text-[0.6875rem] text-amber-900 leading-snug"
      >
        {formatHint(hint)}. Чтобы заменить их, включите поиск в тексте.
      </div>
    {/if}

    <button
      type="button"
      role="menuitemradio"
      aria-checked={isFreeTextActive}
      onclick={() => selectMode(detectedType === 'FREE_TEXT' ? 'auto' : 'free_text')}
      class="w-full px-3 py-1.5 text-left flex items-center justify-between gap-2 hover:bg-[#FAF9F5] cursor-pointer"
    >
      <span>Искать ПДн в тексте</span>
      {#if isFreeTextActive}
        <Icon name="check" class="w-3.5 h-3.5 text-emerald-600 shrink-0" strokeWidth={2.5} />
      {/if}
    </button>

    <button
      type="button"
      role="menuitemradio"
      aria-checked={isHidden}
      onclick={() => selectMode('hide')}
      title="Каждое значение заменяется токеном и восстанавливается по ключу. Для столбцов, которые не распознались сами: зарплата, грейд под другим названием, внутренние коды."
      class="w-full px-3 py-1.5 text-left flex items-center justify-between gap-2 hover:bg-[#FAF9F5] cursor-pointer"
    >
      <span>Скрыть целиком</span>
      {#if isHidden}
        <Icon name="check" class="w-3.5 h-3.5 text-emerald-600 shrink-0" strokeWidth={2.5} />
      {/if}
    </button>

    {#if isFreeTextActive}
      <div id="freetext-categories" class="mt-1 pt-1.5 pb-1 border-t border-[#F0EFEB]">
        <div class="px-3 pb-1 text-[0.6875rem] font-semibold text-[#78716C] tracking-tight">
          Что заменять в тексте
        </div>

        {#if loadingCategories}
          <div class="px-3 py-1.5 text-[0.6875rem] text-[#78716C] italic">
            Считаем найденные данные…
          </div>
        {:else if categoriesError}
          <div class="px-3 py-1.5 text-[0.6875rem] text-[#DC2626]">
            Не удалось определить категории
          </div>
        {:else if categories.length === 0}
          <div class="px-3 py-1.5 text-[0.6875rem] text-[#78716C]">
            В этом столбце персональные данные не найдены
          </div>
        {:else}
          <div class="max-h-48 overflow-y-auto custom-scrollbar">
            {#each categories as cat (cat.type)}
              {@const checked = !excludedList.includes(cat.type)}
              {@const catLabel = COLUMN_TYPE_NAMES[cat.type] || cat.type}
              <label class="w-full px-3 py-1 text-left flex items-center justify-between gap-2 hover:bg-[#FAF9F5] cursor-pointer select-none">
                <span class="flex items-center gap-2 min-w-0">
                  <input
                    type="checkbox"
                    {checked}
                    onchange={() => tableState.toggleFreeTextCategory(sheetName, col, cat.type)}
                    class="w-3.5 h-3.5 rounded border-stone-300 accent-[#1C1917] cursor-pointer shrink-0"
                  />
                  <span class="truncate text-xs text-[#1C1917]">{catLabel}</span>
                </span>
                <span class="text-[0.6875rem] font-mono tabular-nums text-[#78716C] shrink-0">
                  {cat.count}
                </span>
              </label>
            {/each}
          </div>

          {#if allUnchecked}
            <div class="mx-2.5 mt-1.5 px-2 py-1.5 rounded bg-amber-50 border border-amber-200 text-[0.6875rem] text-amber-800 leading-snug">
              Ни одна категория не заменяется: столбец останется без изменений
            </div>
          {/if}
        {/if}
      </div>
    {/if}
  </div>
{/if}
