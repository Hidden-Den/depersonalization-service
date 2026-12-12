<script lang="ts">
  import Icon from '../ui/Icon.svelte';
  import { appState } from '../../stores/appState.svelte';
  import { tableState } from '../../stores/tableState.svelte';
  import type { EntityInfo } from '../../types/domain';
  import { COLUMN_TYPE_NAMES, formatCategoryList } from '../../utils/tokens';

  const activeSheetName = $derived.by(() => {
    const info = appState.currentFileInfo;
    if (info?.sheets && info.sheets.length > 0) {
      return info.sheets[tableState.activeSheetIndex]?.name || '';
    }
    return '';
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

  // Unrecognized columns with PII found in the sample (the preview offers «Текст» for them).
  const hasTextHints = $derived.by(() => {
    const info = appState.currentFileInfo;
    if (!info) return false;
    const hints =
      info.sheets && info.sheets.length > 0
        ? info.sheets[tableState.activeSheetIndex]?.textHints
        : info.textHints;
    return (hints?.length ?? 0) > 0;
  });

  // Columns empty in all the rows the types are found from: checked only when the file is saved.
  // A column the user already gave a mode (text search, off, hide) is settled. A column with no
  // header is left out: a trailing delimiter in CSV exports makes one in every long file (the
  // save still checks it).
  const unsampledNames = $derived.by<string[]>(() => {
    const info = appState.currentFileInfo;
    if (!info) return [];
    const cols =
      info.sheets && info.sheets.length > 0
        ? info.sheets[tableState.activeSheetIndex]?.unsampledColumns
        : info.unsampledColumns;
    return (cols ?? [])
      .filter((c) => tableState.getColumnMode(activeSheetName, c) === 'auto')
      .map((c) => headers[c - 1]?.trim() ?? '')
      .filter((h) => h !== '')
      .map((h) => `«${h}»`);
  });

  const unsampledNote = $derived(
    unsampledNames.length === 1
      ? `Столбец ${unsampledNames[0]} пуст в первых 5000 строках — его проверим при сохранении и предупредим, если в нём найдутся ПДн.`
      : `Столбцы ${unsampledNames.join(', ')} пусты в первых 5000 строках — их проверим при сохранении и предупредим, если в них найдутся ПДн.`
  );

  const headers = $derived.by<string[]>(() => {
    const info = appState.currentFileInfo;
    if (!info) return [];
    if (info.sheets && info.sheets.length > 0) {
      const activeSheet = info.sheets[tableState.activeSheetIndex];
      return activeSheet?.headers || [];
    }
    return info.headers || [];
  });

  const disabledCols = $derived<number[]>(
    tableState.disabledColumnsBySheet[activeSheetName] || []
  );

  interface DisplayEntity extends EntityInfo {
    isManualFreeText?: boolean;
  }

  const displayEntities = $derived.by<DisplayEntity[]>(() => {
    const manualCols = tableState.freeTextCols(activeSheetName);
    // A detected column switched to free text by hand shows its current mode, not the detected type.
    const base: DisplayEntity[] = entities.map((e) =>
      manualCols.includes(e.columnIndex) && e.type !== 'FREE_TEXT'
        ? { ...e, type: 'FREE_TEXT', description: 'вручную', action: 'Токены внутри текста' }
        : { ...e }
    );
    const existingCols = new Set(entities.map((e) => e.columnIndex));
    for (const col of manualCols) {
      if (!existingCols.has(col)) {
        base.push({
          columnIndex: col,
          columnName: headers[col - 1] || '',
          type: 'FREE_TEXT',
          description: 'вручную',
          action: 'Токены внутри текста',
          isManualFreeText: true
        });
      }
    }
    return base;
  });

  const totalCount = $derived(displayEntities.length);
  const activeCount = $derived(
    displayEntities.filter((ent) => !disabledCols.includes(ent.columnIndex)).length
  );

  function getTypeBadge(type: string): string {
    return COLUMN_TYPE_NAMES[type] || type || 'ПДн';
  }

  function toggle(ent: DisplayEntity) {
    // Manual free-text cards are disabled like any other card: the free-text override stays,
    // so the card remains visible and can be switched back on.
    tableState.toggleColumn(activeSheetName, ent.columnIndex);
  }

  function setAll(enabled: boolean) {
    tableState.setColumnsEnabled(
      activeSheetName,
      displayEntities.map((ent) => ent.columnIndex),
      enabled
    );
  }
</script>

{#if appState.currentFileInfo}
  <div>
    {#if displayEntities.length === 0 && hasTextHints}
      <div class="bg-white border border-amber-200 rounded-lg p-5 text-xs text-[#78716C] flex items-center space-x-3 shadow-2xs">
        <div class="w-7 h-7 rounded-full bg-amber-50 border border-amber-200 flex items-center justify-center text-amber-700 shrink-0">
          <Icon name="warning" class="w-4 h-4" strokeWidth={2} />
        </div>
        <div>
          <div class="font-semibold text-[#1C1917] text-sm">Столбцов с ПДн не распознано, но ПДн есть внутри текста</div>
          <div class="text-xs text-[#78716C] mt-0.5 leading-relaxed">
            Пока столбцы не обрабатываются. Включите для них «Текст» в предпросмотре ниже.
          </div>
        </div>
      </div>
    {:else if displayEntities.length === 0 && unsampledNames.length > 0}
      <div id="unsampled-card" class="bg-white border border-[#E8E7E3] rounded-lg p-5 text-xs text-[#78716C] flex items-center space-x-3 shadow-2xs">
        <div class="w-7 h-7 rounded-full bg-stone-50 border border-[#E8E7E3] flex items-center justify-center text-stone-500 shrink-0">
          <Icon name="clock" class="w-4 h-4" strokeWidth={2} />
        </div>
        <div>
          <div class="font-semibold text-[#1C1917] text-sm">В первых 5000 строках персональных данных не найдено</div>
          <div class="text-xs text-[#78716C] mt-0.5 leading-relaxed">{unsampledNote}</div>
        </div>
      </div>
    {:else if displayEntities.length === 0}
      <div class="bg-white border border-[#E8E7E3] rounded-lg p-5 text-xs text-[#78716C] flex items-center space-x-3 shadow-2xs">
        <div class="w-7 h-7 rounded-full bg-emerald-50 border border-emerald-200/80 flex items-center justify-center text-emerald-600 shrink-0">
          <Icon name="check" class="w-4 h-4" strokeWidth={2.5} />
        </div>
        <div>
          <div class="font-semibold text-[#1C1917] text-sm">В файле не обнаружено персональных данных</div>
          <div class="text-xs text-[#78716C] mt-0.5 leading-relaxed">
            {#if appState.currentFileInfo?.fileType === 'table'}
              В таблице нет колонок ФИО, СНИЛС, ИНН, паспортов, телефонов, почты или дат. Все исходные колонки будут сохранены без изменений.
            {:else}
              В документе не найдены ФИО, СНИЛС, ИНН, паспорта, телефоны, email, адреса или даты.
            {/if}
          </div>
        </div>
      </div>
    {:else}
      <!-- Header bar for entities -->
      <div id="entity-cards-header" class="flex items-center justify-between mb-3 px-1">
        <span class="text-xs font-semibold text-[#1C1917] tracking-tight">
          Категории данных
        </span>
        <div class="flex items-center gap-3">
          <button
            id="entity-toggle-all"
            type="button"
            onclick={() => setAll(activeCount === 0)}
            class="text-xs font-medium text-[#57534E] hover:text-[#1C1917] cursor-pointer transition-colors"
          >
            {activeCount === 0 ? 'Выделить всё' : 'Снять всё'}
          </button>
          <span id="entity-count-badge" class="text-xs font-mono text-[#78716C]">
            {activeCount} / {totalCount}
          </span>
        </div>
      </div>

      <!-- Entity Cards Grid -->
      <div
        id="entity-cards-container"
        class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-3"
      >
        {#each displayEntities as ent}
          {@const isDisabled = disabledCols.includes(ent.columnIndex)}
          {@const excludedCats = !isDisabled && ent.type === 'FREE_TEXT' ? tableState.freeTextExclusions(activeSheetName, ent.columnIndex) : []}
          {@const excludedLabels = excludedCats.length > 0 ? formatCategoryList(excludedCats) : ''}
          <div
            class="group relative border transition-all cursor-pointer select-none p-3.5 flex flex-col justify-between rounded-lg pressable hover-sheen {isDisabled
              ? 'border-dashed border-stone-300 bg-[#FAF9F5]/70 opacity-60'
              : 'bg-white border-[#E8E7E3] shadow-2xs'}"
            onclick={() => toggle(ent)}
            role="button"
            tabindex="0"
            onkeydown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') toggle(ent);
            }}
          >
            <!-- Header: Column/Category label + Single Toggle Switch -->
            <div class="flex items-center justify-between gap-2 mb-2">
              <span class="text-[0.6875rem] font-mono font-medium text-[#A8A29E]">
                {appState.currentFileInfo?.fileType === 'text' || appState.currentFileInfo?.fileType === 'pdf' ? 'Категория' : 'Колонка'} {ent.columnIndex}
              </span>

              <!-- Tactile Fluid Toggle Switch -->
              <button
                type="button"
                onclick={(e) => {
                  e.stopPropagation();
                  toggle(ent);
                }}
                title={isDisabled ? 'Включить в обработку' : 'Исключить из обработки'}
                class="relative inline-flex h-4 w-8 shrink-0 cursor-pointer rounded-full p-0.5 transition-colors focus:outline-none {isDisabled
                  ? 'bg-stone-300'
                  : 'bg-emerald-600'}"
              >
                <span
                  class="pointer-events-none inline-block h-3 w-3 rounded-full bg-white shadow-xs toggle-thumb transform {isDisabled
                    ? 'translate-x-0'
                    : 'translate-x-4'}"
                ></span>
              </button>
            </div>

            <!-- Title: fixed min-height ensures no vertical jumps across columns -->
            <div class="min-h-[1.375rem] flex items-center mb-1.5">
              {#if ent.columnName && ent.columnName.trim()}
                <div
                  class="font-semibold text-sm text-[#1C1917] truncate leading-snug {isDisabled ? 'text-stone-400' : ''}"
                  title={ent.columnName}
                >
                  {ent.columnName}
                </div>
              {:else}
                <div
                  class="text-sm font-normal text-stone-400 italic truncate"
                >
                  Без названия
                </div>
              {/if}
            </div>

            <!-- Footer: Type Badge + Description -->
            <div class="flex items-center gap-2 mt-auto pt-1">
              <span
                class="shrink-0 px-1.5 py-0.5 rounded text-[0.625rem] font-mono font-semibold uppercase {isDisabled
                  ? 'bg-stone-200/70 text-stone-500'
                  : 'bg-emerald-50 text-emerald-700 border border-emerald-200/80'}"
              >
                {getTypeBadge(ent.type)}
              </span>
              <span
                class="text-xs text-[#78716C] truncate leading-normal"
              >
                {ent.description}
              </span>
            </div>

            {#if excludedLabels}
              <div
                class="mt-2 pt-1.5 border-t border-[#F0EFEB] flex items-center gap-1.5 text-[0.6875rem] text-amber-700"
                title="Не заменяются: {excludedLabels}"
              >
                <Icon name="eye-off" class="w-3 h-3 shrink-0" />
                <span class="truncate">Не заменяются: {excludedLabels}</span>
              </div>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
    {#if unsampledNames.length > 0 && (displayEntities.length > 0 || hasTextHints)}
      <div id="unsampled-note" class="mt-2 px-1 flex items-start gap-1.5 text-[0.6875rem] text-[#78716C] leading-normal">
        <Icon name="clock" class="w-3 h-3 mt-0.5 shrink-0" />
        <span>{unsampledNote}</span>
      </div>
    {/if}
  </div>
{/if}
