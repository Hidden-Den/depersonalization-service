// Расчёт положения карточки тура относительно подсвеченного элемента.
// Чистая функция без DOM: её легко проверить тестом.

export type Side = 'top' | 'bottom' | 'left' | 'right' | 'center';

export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface Size {
  w: number;
  h: number;
}

export interface CardPosition {
  left: number;
  top: number;
  side: Side;
}

const OPPOSITE: Record<Exclude<Side, 'center'>, Exclude<Side, 'center'>> = {
  top: 'bottom',
  bottom: 'top',
  left: 'right',
  right: 'left'
};

function clamp(v: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, v));
}

/**
 * Возвращает левый верхний угол карточки. Сначала пробует желаемую сторону, затем
 * противоположную и остальные; если места нет нигде — ставит карточку у края экрана,
 * дальнего от элемента. Карточка всегда остаётся в пределах окна с отступом `margin`.
 */
export function placeCard(
  target: Box | null,
  card: Size,
  viewport: Size,
  preferred: Side,
  gap = 14,
  margin = 16
): CardPosition {
  const maxLeft = Math.max(margin, viewport.w - card.w - margin);
  const maxTop = Math.max(margin, viewport.h - card.h - margin);

  if (!target || preferred === 'center') {
    return {
      left: clamp((viewport.w - card.w) / 2, margin, maxLeft),
      top: clamp((viewport.h - card.h) / 2, margin, maxTop),
      side: 'center'
    };
  }

  const fits: Record<Exclude<Side, 'center'>, boolean> = {
    top: target.y - gap - card.h >= margin,
    bottom: target.y + target.h + gap + card.h <= viewport.h - margin,
    left: target.x - gap - card.w >= margin,
    right: target.x + target.w + gap + card.w <= viewport.w - margin
  };

  const order: Exclude<Side, 'center'>[] = [preferred, OPPOSITE[preferred]];
  for (const s of ['bottom', 'top', 'right', 'left'] as const) {
    if (!order.includes(s)) order.push(s);
  }

  const centerX = target.x + target.w / 2 - card.w / 2;
  const centerY = target.y + target.h / 2 - card.h / 2;

  for (const side of order) {
    if (!fits[side]) continue;
    switch (side) {
      case 'top':
        return { left: clamp(centerX, margin, maxLeft), top: target.y - gap - card.h, side };
      case 'bottom':
        return { left: clamp(centerX, margin, maxLeft), top: target.y + target.h + gap, side };
      case 'left':
        return { left: target.x - gap - card.w, top: clamp(centerY, margin, maxTop), side };
      case 'right':
        return { left: target.x + target.w + gap, top: clamp(centerY, margin, maxTop), side };
    }
  }

  // Элемент занимает почти весь экран: карточка поверх него, у дальнего края.
  const targetMid = target.y + target.h / 2;
  return {
    left: clamp(centerX, margin, maxLeft),
    top: targetMid > viewport.h / 2 ? margin : maxTop,
    side: 'center'
  };
}

/** Общая рамка нескольких прямоугольников; пустые (нулевого размера) пропускаются. */
export function unionBox(boxes: Box[]): Box | null {
  const visible = boxes.filter((b) => b.w > 0 && b.h > 0);
  if (visible.length === 0) return null;
  const x1 = Math.min(...visible.map((b) => b.x));
  const y1 = Math.min(...visible.map((b) => b.y));
  const x2 = Math.max(...visible.map((b) => b.x + b.w));
  const y2 = Math.max(...visible.map((b) => b.y + b.h));
  return { x: x1, y: y1, w: x2 - x1, h: y2 - y1 };
}
