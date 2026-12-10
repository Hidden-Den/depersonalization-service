package domain

// AnonymizationStrategy names the anonymization method recorded in the .depmap key.
// Semantic tokens are the only method.
type AnonymizationStrategy string

// StrategySemanticTokens replaces personal data with semantic tokens such as [ФИО_0001].
const StrategySemanticTokens AnonymizationStrategy = "tokens"

// PDFRedactionBox specifies the exact page and coordinates (PDF points 72 DPI) for a redaction blackout plate.
type PDFRedactionBox struct {
	Page   int     `json:"page"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Text   string  `json:"text,omitempty"`
}

// ProcessOptions specifies options for processing and anonymizing a file.
type ProcessOptions struct {
	InputPath                 string                      `json:"inputPath"`
	OutputPath                string                      `json:"outputPath"`
	Salt                      string                      `json:"salt"`
	Columns                   map[string]string           `json:"columns,omitempty"`
	DisabledCols              []int                       `json:"disabledCols"`
	DisabledBySheet           map[string][]int            `json:"disabledBySheet"`
	ColumnModesBySheet        map[string]map[int]string   `json:"columnModesBySheet,omitempty"`
	FreeTextExclusionsBySheet map[string]map[int][]string `json:"freeTextExclusionsBySheet,omitempty"`
	CreateKey                 bool                        `json:"createKey"`
	KeyPassword               string                      `json:"keyPassword"`
	KeyPath                   string                      `json:"keyPath"`
	ShuffleRows               bool                        `json:"shuffleRows"`
	CreateArchive             bool                        `json:"createArchive"`
	ArchivePassword           string                      `json:"archivePassword"`
	ArchivePath               string                      `json:"archivePath,omitempty"`
	PDFRedactionBoxes         []PDFRedactionBox           `json:"pdfRedactionBoxes,omitempty"`
	PDFRedactTerms            []string                    `json:"pdfRedactTerms,omitempty"`
	// PDFKeepBoxes are occurrences the user switched off in the preview: their
	// text stays even when the same value is redacted elsewhere.
	PDFKeepBoxes []PDFRedactionBox `json:"pdfKeepBoxes,omitempty"`
}

// RestoreOptions specifies options for restoring a previously anonymized file using a .depmap key.
type RestoreOptions struct {
	InputPath  string `json:"inputPath"`
	KeyPath    string `json:"keyPath"`
	Password   string `json:"password"`
	OutputPath string `json:"outputPath"`
}

// PreviewOptions specifies column controls applied when generating table preview rows.
type PreviewOptions struct {
	DisabledCols       []int            `json:"disabledCols"`
	FreeTextCols       []int            `json:"freeTextCols"`
	HiddenCols         []int            `json:"hiddenCols,omitempty"`
	FreeTextExclusions map[int][]string `json:"freeTextExclusions,omitempty"`
}
