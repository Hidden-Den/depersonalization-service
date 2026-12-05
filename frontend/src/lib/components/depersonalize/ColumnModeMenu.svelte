<script lang="ts">
  import { tableState } from '../../stores/tableState.svelte';
  import type { ColumnMode } from '../../types/domain';
  import { COLUMN_TYPE_NAMES } from '../../utils/tokens';
  import Icon from '../ui/Icon.svelte';

  interface Props {
    sheetName: string;
    col: number;
    detectedType: string | null;
  }

  const { sheetName, col, detectedType }: Props = $props();

  let open = $state(false);
  let buttonEl: HTMLButtonElement | undefined = $state();
  let menuEl: HTMLDivElement | undefined = $state();
  let menuTop = $state(0);
  let menuLeft = $state(0);

  const mode = $derived(tableState.getColumnMode(sheetName, col));
  const isFreeTextActive = $derived(
    mode === 'free_text' || (mode === 'auto' && detectedType === 'FREE_TEXT')
  );
  const isWholeCellActive = $derived(
    mode === 'auto' && detectedType !== null && detectedType !== 'FREE_TEXT'
  );
  const isOff = $derived(mode === 'off');
  const hasManualFreeText = $derived(tableState.freeTextCols(sheetName).includes(col));

  const badgeLabel = $derived.by(() => {
    if (isOff) {
      if (detectedType === 'FREE_TEXT' || hasManualFreeText) return 'Текст';
      if (detectedType) return 'ПДн';
      return 'Выкл';
    }
    if (isFreeTextActive) return 'Текст';
    if (isWholeCellActive) return 'ПДн';
    return '+';
  });

  const badgeClass = $derived.by(() => {
    if (isOff) {
      return 'text-stone-500 bg-stone-100 border-stone-200 line-through';
    }
    if (isFreeTextActive || isWholeCellActive) {
      return 'text-emerald-700 bg-emerald-50 border-emerald-200 font-medium';
    }
    return 'text-stone-400 bg-stone-50 border-stone-200 hover:text-stone-600 hover:border-stone-300';
  });

  const badgeTitle = $derived.by(() => {
    if (isOff) return 'Обработка отключена';
    if (isFreeTextActive) return 'Свободный текст: токены внутри текста';
    if (isWholeCellActive) return `Замена ячейки целиком: ${COLUMN_TYPE_NAMES[detectedType!] || detectedType}`;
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

  function menuItems(): HTMLButtonElement[] {
    return menuEl ? Array.from(menuEl.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')) : [];
  }

  function focusItem(index: number) {
    const items = menuItems();
    if (items.length === 0) return;
    items[(index + items.length) % items.length]?.focus();
  }

  function onMenuKeyDown(e: KeyboardEvent) {
    const items = menuItems();
    const current = items.indexOf(document.activeElement as HTMLButtonElement);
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
        open = false;
        break;
    }
  }

  function toggleMenu(e: MouseEvent) {
    e.stopPropagation();
    if (open) {
      open = false;
    } else {
      updatePosition();
      open = true;
    }
  }

  function selectMode(next: ColumnMode) {
    tableState.setColumnMode(sheetName, col, next);
    open = false;
    buttonEl?.focus();
  }

  $effect(() => {
    if (!open || !menuEl) return;
    // Measure the rendered menu for placement, then move focus to the checked item.
    updatePosition();
    const items = menuItems();
    const checked = items.findIndex((el) => el.getAttribute('aria-checked') === 'true');
    focusItem(checked >= 0 ? checked : 0);
  });

  $effect(() => {
    if (!open) return;

    function onDocMouseDown(e: MouseEvent) {
      const target = e.target as Node | null;
      if (buttonEl?.contains(target) || menuEl?.contains(target)) return;
      open = false;
    }

    function onDocKeyDown(e: KeyboardEvent) {
      if (e.key === 'Escape') {
        e.stopPropagation();
        open = false;
        buttonEl?.focus();
      }
    }

    function onScrollOrResize() {
      open = false;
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

{#if open}
  <div
    bind:this={menuEl}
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
  </div>
{/if}
