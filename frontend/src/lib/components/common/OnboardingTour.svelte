<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { tourState } from '../../stores/tourState.svelte';
  import { appState } from '../../stores/appState.svelte';
  import { placeCard, unionBox, type Box } from '../../tour/placement';

  const PAD = 6;

  let target = $state<Box | null>(null);
  let viewport = $state({ w: 0, h: 0 });
  let cardEl = $state<HTMLDivElement | null>(null);
  let cardW = $state(0);
  let cardH = $state(0);
  let primaryBtn = $state<HTMLButtonElement | null>(null);
  // Плавное перемещение карточки включаем только после первой расстановки,
  // иначе при открытии она «прилетает» из угла экрана.
  let placed = $state(false);

  const step = $derived(tourState.step);
  const total = tourState.steps.length;
  const showSpot = $derived(tourState.active && !tourState.confirmPending);

  const spot = $derived(
    target
      ? { x: target.x - PAD, y: target.y - PAD, w: target.w + PAD * 2, h: target.h + PAD * 2 }
      : { x: viewport.w / 2, y: viewport.h / 2, w: 0, h: 0 }
  );

  // Отображаемый вырез плавно догоняет spot. Анимируем в JS и рисуем SVG-маской:
  // огромная box-shadow вокруг элемента в WebKit (WKWebView) создаёт гигантский
  // слой отрисовки и роняет процесс страницы.
  let shown = $state<Box>({ x: 0, y: 0, w: 0, h: 0 });
  let shownInit = false;

  function roundedRect(b: Box, r: number): string {
    const rr = Math.max(0, Math.min(r, b.w / 2, b.h / 2));
    const { x, y, w, h } = b;
    return `M${x + rr} ${y}H${x + w - rr}A${rr} ${rr} 0 0 1 ${x + w} ${y + rr}V${y + h - rr}A${rr} ${rr} 0 0 1 ${x + w - rr} ${y + h}H${x + rr}A${rr} ${rr} 0 0 1 ${x} ${y + h - rr}V${y + rr}A${rr} ${rr} 0 0 1 ${x + rr} ${y}Z`;
  }

  const maskPath = $derived(
    `M0 0H${viewport.w}V${viewport.h}H0Z ` +
      (showSpot && shown.w > 0.5 && shown.h > 0.5 ? roundedRect(shown, 10) : '')
  );

  const pos = $derived(
    placeCard(
      tourState.confirmPending ? null : target ? spot : null,
      { w: cardW, h: cardH },
      viewport,
      tourState.confirmPending ? 'center' : step.placement
    )
  );

  function measure(): Box | null {
    if (!step.target) return null;
    const boxes = Array.from(document.querySelectorAll<HTMLElement>(step.target)).map((el) => {
      const r = el.getBoundingClientRect();
      return { x: r.left, y: r.top, w: r.width, h: r.height };
    });
    return unionBox(boxes);
  }

  function sameBox(a: Box | null, b: Box | null): boolean {
    if (a === b) return true;
    if (!a || !b) return false;
    return (
      Math.abs(a.x - b.x) < 0.5 && Math.abs(a.y - b.y) < 0.5 && Math.abs(a.w - b.w) < 0.5 && Math.abs(a.h - b.h) < 0.5
    );
  }

  // Пока тур открыт, каждую рамку сверяем положение элемента: так спотлайт следует
  // за прокруткой, сменой масштаба, ресайзом окна и анимациями без отдельных подписок.
  $effect(() => {
    if (!showSpot) return;
    // Цикл живёт в колбэках requestAnimationFrame, а не в теле эффекта: так чтение
    // и запись target/viewport не становятся зависимостями самого эффекта.
    let raf = 0;
    let last = performance.now();
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    const loop = (now: number) => {
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      if (vw !== viewport.w || vh !== viewport.h) viewport = { w: vw, h: vh };
      const next = tourState.busy ? target : measure();
      if (!sameBox(next, target)) target = next;

      const goal = spot;
      if (!shownInit || reduce) {
        shownInit = true;
        if (!sameBox(shown, goal)) shown = { ...goal };
      } else if (!sameBox(shown, goal)) {
        const k = 1 - Math.exp(-(now - last) / 70);
        shown = {
          x: shown.x + (goal.x - shown.x) * k,
          y: shown.y + (goal.y - shown.y) * k,
          w: shown.w + (goal.w - shown.w) * k,
          h: shown.h + (goal.h - shown.h) * k
        };
      }
      last = now;
      if (!placed && cardW > 0 && viewport.w > 0) placed = true;
      raf = requestAnimationFrame(loop);
    };
    raf = requestAnimationFrame(loop);
    return () => {
      cancelAnimationFrame(raf);
      placed = false;
    };
  });

  $effect(() => {
    if (!tourState.active) return;
    untrack(() => {
      viewport = { w: window.innerWidth, h: window.innerHeight };
    });
  });

  // При смене шага: прокручиваем элемент в зону видимости и переводим фокус на основную кнопку.
  $effect(() => {
    if (!tourState.active) return;
    const id = tourState.confirmPending ? 'confirm' : step.id;
    const selector = step.target;
    void id;
    let cancelled = false;
    tick().then(() => {
      if (cancelled) return;
      if (selector && !tourState.confirmPending) {
        const el = document.querySelector<HTMLElement>(selector);
        if (el) {
          const r = el.getBoundingClientRect();
          if (r.top < 0 || r.bottom > window.innerHeight) {
            const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
            el.scrollIntoView({ block: 'center', behavior: reduce ? 'auto' : 'smooth' });
          }
        }
      }
      // Окна приложения забирают фокус при открытии — возвращаем его в карточку чуть позже.
      setTimeout(() => {
        if (!cancelled) primaryBtn?.focus({ preventScroll: true });
      }, 60);
    });
    return () => {
      cancelled = true;
    };
  });

  const ZOOM_KEYS = new Set(['=', '+', '-', '_', '0']);
  const ZOOM_CODES = new Set(['Equal', 'Minus', 'Digit0', 'NumpadAdd', 'NumpadSubtract', 'Numpad0']);

  function onKeydown(e: KeyboardEvent) {
    if (!tourState.active) return;
    const handled = () => {
      e.preventDefault();
      e.stopImmediatePropagation();
    };

    if (e.key === 'Escape') {
      handled();
      if (tourState.confirmPending) tourState.cancelStart();
      else tourState.finish();
      return;
    }
    if (e.key === 'Tab') {
      // Держим фокус внутри карточки тура, даже если под ней открыто окно приложения.
      handled();
      const items = Array.from(cardEl?.querySelectorAll<HTMLButtonElement>('button:not([disabled])') ?? []);
      if (items.length === 0) return;
      const at = items.indexOf(document.activeElement as HTMLButtonElement);
      const nextAt = e.shiftKey ? (at <= 0 ? items.length - 1 : at - 1) : at === items.length - 1 ? 0 : at + 1;
      items[nextAt]?.focus();
      return;
    }
    if (tourState.confirmPending) return;
    if (e.key === 'ArrowRight') {
      handled();
      tourState.next();
    } else if (e.key === 'ArrowLeft') {
      handled();
      tourState.prev();
    } else if (e.ctrlKey || e.metaKey) {
      // Масштаб (Ctrl/Cmd + / − / 0) оставляем приложению, остальные сочетания во время тура глушим.
      if (!e.altKey && ZOOM_KEYS.has(e.key)) return;
      if (!e.altKey && ZOOM_CODES.has(e.code)) return;
      handled();
    } else if (e.key !== 'Enter' && e.key !== ' ') {
      e.stopImmediatePropagation();
    }
  }

  $effect(() => {
    if (!tourState.active) return;
    window.addEventListener('keydown', onKeydown, true);
    return () => window.removeEventListener('keydown', onKeydown, true);
  });

  // После закрытия тура возвращаем фокус туда, где он был до открытия (например, на кнопку «?»).
  $effect(() => {
    if (!tourState.active) return;
    const previous = untrack(() => document.activeElement);
    return () => {
      if (previous instanceof HTMLElement && previous !== document.body && previous.isConnected) {
        previous.focus({ preventScroll: true });
      }
    };
  });

  const confirmFileName = $derived(appState.currentFileInfo?.name || appState.loadingFileName || 'текущий файл');
</script>

{#if tourState.active}
  <div class="fixed inset-0 z-[100]" id="onboarding-tour">
    <!-- Подложка перехватывает клики: во время тура интерфейс только показывается. -->
    <div class="absolute inset-0" aria-hidden="true"></div>

    <svg
      class="fixed inset-0 pointer-events-none"
      width={viewport.w}
      height={viewport.h}
      viewBox="0 0 {viewport.w} {viewport.h}"
      aria-hidden="true"
    >
      <path d={maskPath} fill="rgba(28, 25, 23, 0.5)" fill-rule="evenodd" />
      {#if target && showSpot && shown.w > 1}
        <path d={roundedRect(shown, 10)} fill="none" stroke="rgba(255, 255, 255, 0.95)" stroke-width="2" />
      {/if}
    </svg>

    <div
      bind:this={cardEl}
      bind:clientWidth={cardW}
      bind:clientHeight={cardH}
      class="tour-card fixed w-[22rem] max-w-[calc(100vw-2rem)] bg-white border border-[#E8E7E3] rounded-xl shadow-2xl"
      class:invisible={cardW === 0}
      class:tour-card--moving={placed}
      style:left="{pos.left}px"
      style:top="{pos.top}px"
      role="dialog"
      aria-modal="true"
      aria-labelledby="tour-title"
      aria-describedby="tour-body"
    >
      {#if tourState.confirmPending}
        <div class="p-5 flex flex-col gap-3 tour-fade">
          <div class="text-[0.6875rem] font-mono text-[#A8A29E] uppercase tracking-wider">Обучение</div>
          <h2 id="tour-title" class="text-sm font-semibold text-[#1C1917] tracking-tight">Закрыть открытый файл?</h2>
          <p id="tour-body" class="text-xs text-[#57534E] leading-relaxed">
            Обучение покажет работу программы на демо-файле. «{confirmFileName}» будет закрыт, настройки категорий и столбцов для него сбросятся. Сам файл на диске не изменится.
          </p>
          <div class="flex items-center justify-end gap-2 pt-1">
            <button
              type="button"
              onclick={() => tourState.cancelStart()}
              class="h-7 px-3 bg-white hover:bg-[#FAF9F5] text-[#1C1917] border border-[#E8E7E3] rounded-md text-xs font-medium shadow-2xs pressable cursor-pointer"
            >
              Отмена
            </button>
            <button
              bind:this={primaryBtn}
              type="button"
              onclick={() => tourState.confirmStart()}
              class="h-7 px-3.5 bg-[#1C1917] hover:bg-[#292524] text-white rounded-md text-xs font-semibold shadow-xs pressable cursor-pointer"
            >
              Закрыть и начать
            </button>
          </div>
        </div>
      {:else}
        {#key step.id}
          <div class="p-5 flex flex-col gap-3 tour-fade">
            <div class="flex items-center justify-between">
              <span class="text-[0.6875rem] font-mono text-[#A8A29E]">{tourState.index + 1} из {total}</span>
              {#if !tourState.isLast}
                <button
                  type="button"
                  onclick={() => tourState.finish()}
                  class="text-[0.6875rem] font-medium text-[#A8A29E] hover:text-[#1C1917] cursor-pointer transition-colors"
                >
                  Пропустить
                </button>
              {/if}
            </div>

            <h2 id="tour-title" class="text-sm font-semibold text-[#1C1917] tracking-tight">{step.title}</h2>
            <p id="tour-body" class="text-xs text-[#57534E] leading-relaxed">{step.body}</p>

            <div class="flex items-center justify-between pt-1">
              <div class="flex items-center gap-1" aria-hidden="true">
                {#each tourState.steps as s, i (s.id)}
                  <span
                    class="h-1 rounded-full transition-all duration-300 {i === tourState.index
                      ? 'w-4 bg-[#1C1917]'
                      : i < tourState.index
                        ? 'w-1 bg-[#78716C]'
                        : 'w-1 bg-[#E8E7E3]'}"
                  ></span>
                {/each}
              </div>

              <div class="flex items-center gap-2">
                {#if !tourState.isFirst}
                  <button
                    type="button"
                    onclick={() => tourState.prev()}
                    disabled={tourState.busy}
                    class="h-7 px-3 bg-white hover:bg-[#FAF9F5] text-[#1C1917] border border-[#E8E7E3] rounded-md text-xs font-medium shadow-2xs pressable cursor-pointer disabled:opacity-50 disabled:cursor-default"
                  >
                    Назад
                  </button>
                {/if}
                <button
                  bind:this={primaryBtn}
                  type="button"
                  onclick={() => tourState.next()}
                  disabled={tourState.busy}
                  aria-busy={tourState.busy}
                  class="h-7 px-3.5 bg-[#1C1917] hover:bg-[#292524] text-white rounded-md text-xs font-semibold shadow-xs pressable cursor-pointer disabled:bg-stone-400 disabled:cursor-default min-w-[4.5rem]"
                >
                  {#if tourState.busy}
                    <span class="inline-block w-3 h-3 border-[1.5px] border-white/40 border-t-white rounded-full animate-spin align-[-2px]" aria-hidden="true"></span>
                    <span class="sr-only">Загрузка</span>
                  {:else if tourState.isFirst}
                    Начать
                  {:else if tourState.isLast}
                    Начать работу
                  {:else}
                    Далее
                  {/if}
                </button>
              </div>
            </div>
          </div>
        {/key}
      {/if}
    </div>
  </div>
{/if}

<style>
  .tour-card--moving {
    transition:
      left var(--dur-surface) var(--ease-apple-fluid),
      top var(--dur-surface) var(--ease-apple-fluid);
  }

  .tour-fade {
    animation: tour-fade var(--dur-surface) var(--ease-apple-fluid);
  }

  @keyframes tour-fade {
    from {
      opacity: 0;
      transform: translateY(4px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .tour-card--moving {
      transition: none;
    }
    .tour-fade {
      animation: none;
    }
  }
</style>
