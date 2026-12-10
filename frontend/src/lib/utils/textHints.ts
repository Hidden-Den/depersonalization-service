import type { ColumnTextHint } from '../types/domain';
import { formatCategoryList } from './tokens';

/** True for 1, 21, 31… but not 11: the forms Russian uses with singular agreement. */
function singularForm(n: number): boolean {
  return n % 10 === 1 && n % 100 !== 11;
}

/** «в 3 строках из 200 проверенных» */
export function formatHintCount(h: ColumnTextHint): string {
  const rows = singularForm(h.cells) ? 'строке' : 'строках';
  const checked = singularForm(h.sampled) ? 'проверенной' : 'проверенных';
  return `в ${h.cells} ${rows} из ${h.sampled} ${checked}`;
}

/** «ПДн в 3 строках из 200 проверенных: ФИО, Телефон» */
export function formatHint(h: ColumnTextHint): string {
  return `ПДн ${formatHintCount(h)}: ${formatCategoryList(h.categories)}`;
}
