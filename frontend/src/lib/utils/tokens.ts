import type { CategoryCount } from '../types/domain';

export const COLUMN_TYPE_NAMES: Record<string, string> = {
  FIO: 'ФИО',
  LAST_NAME: 'Фамилия',
  FIRST_NAME: 'Имя',
  PATRONYMIC: 'Отчество',
  SNILS: 'СНИЛС',
  INN: 'ИНН',
  PASSPORT: 'Паспорт',
  OMS: 'Полис ОМС',
  ID_DOC: 'Документы личности',
  PHONE: 'Телефон',
  BANK_CARD: 'Карта',
  CARD: 'Карта',
  DATE: 'Дата',
  BIRTHDAY: 'Дата',
  EMAIL: 'Email',
  ADDRESS: 'Адрес',
  OGRNIP: 'ОГРНИП',
  VEHICLE: 'Транспорт',
  NET_ID: 'IP и MAC',
  ACCOUNT: 'Аккаунты',
  SPECIAL: 'Особые категории',
  GRADE: 'Грейд',
  SALARY: 'Зарплата',
  HIDDEN: 'Скрыто',
  ORG_NAME: 'ИП в названиях',
  BANK_ACCOUNT: 'Банковский счёт',
  EMPLOYEE_ID: 'Табель',
  FREE_TEXT: 'Свободный текст'
};

export const CATEGORY_ORDER: readonly string[] = Object.keys(COLUMN_TYPE_NAMES);

export function sortCategoryCounts(items: CategoryCount[]): CategoryCount[] {
  return [...items].sort((a, b) => {
    if (a.count !== b.count) return b.count - a.count;
    const ia = CATEGORY_ORDER.indexOf(a.type);
    const ib = CATEGORY_ORDER.indexOf(b.type);
    if (ia !== -1 && ib !== -1 && ia !== ib) return ia - ib;
    if (ia !== -1 && ib === -1) return -1;
    if (ia === -1 && ib !== -1) return 1;
    return a.type.localeCompare(b.type);
  });
}

export function formatCategoryList(types: string[]): string {
  return types.map((t) => COLUMN_TYPE_NAMES[t] || t).join(', ');
}

export interface TokenSegment {
  text: string;
  isToken: boolean;
}

const TOKEN_RE = /\[[\p{L}\p{N}_]+\]/gu;

export function splitTokens(text: string): TokenSegment[] {
  if (!text) return [];
  const result: TokenSegment[] = [];
  let lastIndex = 0;
  TOKEN_RE.lastIndex = 0;

  let match: RegExpExecArray | null;
  while ((match = TOKEN_RE.exec(text)) !== null) {
    if (match.index > lastIndex) {
      result.push({ text: text.slice(lastIndex, match.index), isToken: false });
    }
    result.push({ text: match[0], isToken: true });
    lastIndex = match.index + match[0].length;
  }

  if (lastIndex < text.length) {
    result.push({ text: text.slice(lastIndex), isToken: false });
  }

  return result;
}
