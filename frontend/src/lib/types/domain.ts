export interface EntityInfo {
  columnIndex: number;
  columnName: string;
  type: string;
  description: string;
  action: string;
}

export interface PreviewRow {
  index: number;
  before: string[];
  after: string[];
}

/**
 * PII found inside the sample cells of a column whose type was not recognized: such a
 * column stays untouched until the user switches on free-text search («Текст»).
 */
export interface ColumnTextHint {
  /** 1-based column index. */
  columnIndex: number;
  /** Sample cells with PII. */
  cells: number;
  /** Non-empty sample cells. */
  sampled: number;
  /** Canonical categories, the most frequent first. */
  categories: string[];
}

export interface SheetInfo {
  name: string;
  index: number;
  rowCount: number;
  headers: string[];
  entities: EntityInfo[];
  previewRows: PreviewRow[];
  textHints?: ColumnTextHint[];
  /** 1-based columns empty in the whole 5000-row sample: they are checked on save. */
  unsampledColumns?: number[];
}

export interface DocxTextSnippet {
  original: string;
  anonymized: string;
  type: string;
  /** 1-based PDF page where Go found the entity; absent for other formats. */
  page?: number;
}

export interface TextParagraphSegment {
  text: string;
  isEntity: boolean;
  type?: string;
  original?: string;
  anonymized?: string;
  isBold?: boolean;
  isItalic?: boolean;
  isUnderline?: boolean;
  isStrike?: boolean;
  isCode?: boolean;
}

export interface TextParagraphPreview {
  index: number;
  segments: TextParagraphSegment[];
  table?: TextTablePreview;
}

export interface TextTableCellPreview {
  segments: TextParagraphSegment[];
  alignment?: 'left' | 'center' | 'right' | 'justify' | string;
}

export interface TextTableRowPreview {
  isHeader?: boolean;
  cells: TextTableCellPreview[];
}

export interface TextTablePreview {
  rows: TextTableRowPreview[];
}

export interface TextDocumentBlock {
  type: 'paragraph' | 'heading' | 'table' | string;
  index: number;
  segments?: TextParagraphSegment[];
  table?: TextTablePreview;
  alignment?: 'left' | 'center' | 'right' | 'justify' | string;
  headingLevel?: number;
  firstLineIndent?: boolean;
  isList?: boolean;
  isEmpty?: boolean;
}

export interface FileInfo {
  path: string;
  name: string;
  extension: string;
  fileType: 'table' | 'text' | 'pdf' | string;
  format: string;
  supportedExportFormats?: string[];
  size: number;
  rowCount: number;
  paragraphCount?: number;
  pageCount: number;
  entities: EntityInfo[];
  textHints?: ColumnTextHint[];
  unsampledColumns?: number[];
  headers: string[];
  previewRows: PreviewRow[];
  sheets?: SheetInfo[];
  activeSheet?: string;
  textSnippets?: DocxTextSnippet[];
  paragraphPreviews?: TextParagraphPreview[];
  documentBlocks?: TextDocumentBlock[];
  pdfTextSnippet?: string;
  pdfRedactedSnippet?: string;
}

export type ColumnMode = 'auto' | 'free_text' | 'hide' | 'off';

export interface PreviewOptions {
  disabledCols: number[];
  freeTextCols: number[];
  hiddenCols?: number[];
  freeTextExclusions?: Record<number, string[]>;
}

export interface CategoryCount {
  type: string;
  count: number;
}

export interface PDFRedactionBox {
  page: number;
  x: number;
  y: number;
  width: number;
  height: number;
  text?: string;
}

export interface ProcessOptions {
  inputPath: string;
  outputPath?: string;
  salt?: string;
  disabledCols?: number[];
  disabledBySheet?: Record<string, number[]>;
  columnModesBySheet?: Record<string, Record<number, ColumnMode>>;
  freeTextExclusionsBySheet?: Record<string, Record<number, string[]>>;
  createKey?: boolean;
  keyPassword?: string;
  keyPath?: string;
  shuffleRows?: boolean;
  createArchive?: boolean;
  archivePassword?: string;
  archivePath?: string;
  pdfRedactionBoxes?: PDFRedactionBox[];
  pdfRedactTerms?: string[];
  pdfKeepBoxes?: PDFRedactionBox[];
}

export interface ProcessResult {
  success: boolean;
  inputPath: string;
  outputPath: string;
  keyPath?: string;
  rowsCount: number;
  entitiesCount: number;
  durationMs: number;
  message: string;
  error?: string;
  effectivePassword?: string;
  keyPasswordGenerated?: boolean;
  archivePath?: string;
  archivePassword?: string;
  archivePasswordGenerated?: boolean;
  uncheckedColumns?: UncheckedColumn[];
}

/** A column left as it was: empty in all the rows its type is found from, PII below them. */
export interface UncheckedColumn {
  sheet: string;
  column: number; // 1-based
  header: string;
  cells: number;
  checked: number;
  categories: string[];
}

export interface AuditRecord {
  timestamp: string;
  username: string;
  hostname: string;
  operation: string;
  source_file: string;
  source_hash: string;
  result_file: string;
  result_hash: string;
  records_count: number;
  entities?: string[];
  key_created: boolean;
  status: 'success' | 'canceled' | 'error';
  error?: string;
}

export interface KeyFileInfo {
  path: string;
  originalFileName: string;
  createdAt: string;
  recordsCount: number;
  valid: boolean;
  error?: string;
}

export interface RestoreOptions {
  inputPath: string;
  keyPath: string;
  password?: string;
  outputPath: string;
}

export interface RestoreResult {
  success: boolean;
  inputPath: string;
  keyPath: string;
  outputPath: string;
  restoredCells: number;
  durationMs: number;
  error?: string;
}

/** Ссылка на чат поддержки и её QR-код (SVG), см. internal/desktop/support.go. */
export interface SupportLink {
  url: string;
  qrSvg: string;
}

export interface AppInfo {
  version: string;
  os: string;
  arch: string;
}

export interface ProgressEventData {
  processed: number;
  total: number;
  percent: number;
}

export interface PasswordValidationResult {
  valid: boolean;
  score: number;
  errors: string[];
  minLength: boolean;
  hasUppercase: boolean;
  hasLowercase: boolean;
  hasDigit: boolean;
  hasSpecial: boolean;
  onlyLatin: boolean;
}



