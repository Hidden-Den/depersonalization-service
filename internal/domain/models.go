package domain

// EntityInfo describes a detected sensitive data column or entity.
type EntityInfo struct {
	ColumnIndex int    `json:"columnIndex"`
	ColumnName  string `json:"columnName"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Action      string `json:"action"`
}

// PreviewRow represents a single row showing values before and after anonymization.
type PreviewRow struct {
	Index  int      `json:"index"`
	Before []string `json:"before"`
	After  []string `json:"after"`
}

// CategoryCount holds the number of detected PII fragments of a canonical category
// inside a free-text column across all data rows.
type CategoryCount struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// ColumnTextHint reports PII found inside the sample cells of a column whose type was not
// recognized, so the UI can offer free-text search («Текст») for it. Counts and categories only.
type ColumnTextHint struct {
	ColumnIndex int      `json:"columnIndex"` // 1-based
	Cells       int      `json:"cells"`       // sample cells with PII
	Sampled     int      `json:"sampled"`     // non-empty sample cells
	Categories  []string `json:"categories"`  // canonical categories, the most frequent first
}

// SheetInfo represents metadata, detected entities, and preview rows of an individual sheet in a workbook.
type SheetInfo struct {
	Name        string       `json:"name"`
	Index       int          `json:"index"` // 0-based
	RowCount    int          `json:"rowCount"`
	Headers     []string     `json:"headers"`
	Entities    []EntityInfo `json:"entities"`
	PreviewRows []PreviewRow `json:"previewRows"`
	// TextHints lists the unrecognized columns with PII found in the sample.
	TextHints []ColumnTextHint `json:"textHints,omitempty"`
	// UnsampledColumns lists (1-based) the columns empty in the whole sample: they are
	// checked when the file is saved.
	UnsampledColumns []int `json:"unsampledColumns,omitempty"`
}

// FileInfo holds metadata, detected entities, and preview rows for an inspected file.
type FileInfo struct {
	Path                   string                 `json:"path"`
	Name                   string                 `json:"name"`
	Extension              string                 `json:"extension"`
	FileType               string                 `json:"fileType"` // "table", "text", or "pdf"
	Format                 string                 `json:"format"`   // "xlsx", "xlsb", "ods", "xls", "csv", "docx", "odt", "pdf"
	SupportedExportFormats []string               `json:"supportedExportFormats,omitempty"`
	Size                   int64                  `json:"size"`
	RowCount               int                    `json:"rowCount"`
	ParagraphCount         int                    `json:"paragraphCount,omitempty"`
	PageCount              int                    `json:"pageCount"`
	Entities               []EntityInfo           `json:"entities"`
	TextHints              []ColumnTextHint       `json:"textHints,omitempty"`
	UnsampledColumns       []int                  `json:"unsampledColumns,omitempty"`
	Headers                []string               `json:"headers"`
	PreviewRows            []PreviewRow           `json:"previewRows"`
	Sheets                 []SheetInfo            `json:"sheets,omitempty"`
	ActiveSheet            string                 `json:"activeSheet,omitempty"`
	TextSnippets           []DocxTextSnippet      `json:"textSnippets,omitempty"`
	ParagraphPreviews      []TextParagraphPreview `json:"paragraphPreviews,omitempty"`
	DocumentBlocks         []TextDocumentBlock    `json:"documentBlocks,omitempty"`
	PDFTextSnippet         string                 `json:"pdfTextSnippet,omitempty"`
	PDFRedactedSnippet     string                 `json:"pdfRedactedSnippet,omitempty"`
}

const (
	// MaxPDFInteractiveFileSize is the maximum file size (100 MB) permitted for PDF documents.
	// PDF files exceeding this limit are safely restricted to prevent out-of-memory crashes during browser canvas/base64 rendering.
	// Streaming formats (CSV, TSV, XLSX, XLSB, ODS, XLS, DOCX, ODT, TXT) are not subject to this restriction.
	MaxPDFInteractiveFileSize = 100 * 1024 * 1024 // 100 MB

	// MaxBase64PreviewFileSize is the maximum file size (100 MB) permitted for base64 encoding over IPC.
	MaxBase64PreviewFileSize = MaxPDFInteractiveFileSize
)

// DocxTextSnippet represents a single detected entity snippet.
type DocxTextSnippet struct {
	Original   string `json:"original"`
	Anonymized string `json:"anonymized"`
	Type       string `json:"type"`
	// Page is the 1-based PDF page the entity was found on; 0 when unknown or not a PDF.
	Page int `json:"page,omitempty"`
}

// TextParagraphSegment represents a piece of text inside a paragraph, indicating if it was anonymized.
type TextParagraphSegment struct {
	Text        string `json:"text"`
	IsEntity    bool   `json:"isEntity"`
	Type        string `json:"type,omitempty"`
	Original    string `json:"original,omitempty"`
	Anonymized  string `json:"anonymized,omitempty"`
	IsBold      bool   `json:"isBold,omitempty"`
	IsItalic    bool   `json:"isItalic,omitempty"`
	IsUnderline bool   `json:"isUnderline,omitempty"`
	IsStrike    bool   `json:"isStrike,omitempty"`
	IsCode      bool   `json:"isCode,omitempty"`
}

// TextTableCellPreview represents a cell inside a table row for Word-like preview.
type TextTableCellPreview struct {
	Segments  []TextParagraphSegment `json:"segments"`
	Alignment string                 `json:"alignment,omitempty"`
}

// TextTableRowPreview represents a table row for Word-like preview.
type TextTableRowPreview struct {
	IsHeader bool                   `json:"isHeader,omitempty"`
	Cells    []TextTableCellPreview `json:"cells"`
}

// TextTablePreview represents a structured table for Word-like preview.
type TextTablePreview struct {
	Rows []TextTableRowPreview `json:"rows"`
}

// TextDocumentBlock represents either a top-level paragraph, heading, or a table in a document.
type TextDocumentBlock struct {
	Type            string                 `json:"type"` // "paragraph", "heading", or "table"
	Index           int                    `json:"index"`
	Segments        []TextParagraphSegment `json:"segments,omitempty"`
	Table           *TextTablePreview      `json:"table,omitempty"`
	Alignment       string                 `json:"alignment,omitempty"` // "left", "center", "right", "justify"
	HeadingLevel    int                    `json:"headingLevel,omitempty"`
	FirstLineIndent bool                   `json:"firstLineIndent,omitempty"`
	IsList          bool                   `json:"isList,omitempty"`
	IsEmpty         bool                   `json:"isEmpty,omitempty"`
}

// TextParagraphPreview holds the segmented text of a paragraph for inline Word-like document preview.
type TextParagraphPreview struct {
	Index    int                    `json:"index"`
	Segments []TextParagraphSegment `json:"segments"`
	Table    *TextTablePreview      `json:"table,omitempty"`
}
