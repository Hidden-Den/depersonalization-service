export const COLUMN_TYPE_NAMES: Record<string, string> = {
  FIO: 'ФИО',
  LAST_NAME: 'Фамилия',
  FIRST_NAME: 'Имя',
  PATRONYMIC: 'Отчество',
  SNILS: 'СНИЛС',
  INN: 'ИНН',
  PASSPORT: 'Паспорт',
  PHONE: 'Телефон',
  BANK_CARD: 'Карта',
  CARD: 'Карта',
  DATE: 'Дата',
  BIRTHDAY: 'Дата',
  EMAIL: 'Email',
  ADDRESS: 'Адрес',
  GRADE: 'Грейд',
  EMPLOYEE_ID: 'Табель',
  FREE_TEXT: 'Свободный текст'
};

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
