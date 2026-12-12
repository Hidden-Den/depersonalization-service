package domain

// ProcessResult holds the outcome of a batch anonymization run.
type ProcessResult struct {
	Success                  bool   `json:"success"`
	InputPath                string `json:"inputPath"`
	OutputPath               string `json:"outputPath"`
	KeyPath                  string `json:"keyPath,omitempty"`
	RowsCount                int    `json:"rowsCount"`
	EntitiesCount            int    `json:"entitiesCount"`
	DurationMs               int64  `json:"durationMs"`
	Message                  string `json:"message"`
	Error                    string `json:"error,omitempty"`
	EffectivePassword        string `json:"effectivePassword,omitempty"`
	KeyPasswordGenerated     bool   `json:"keyPasswordGenerated,omitempty"`
	ArchivePath              string `json:"archivePath,omitempty"`
	ArchivePassword          string `json:"archivePassword,omitempty"`
	ArchivePasswordGenerated bool   `json:"archivePasswordGenerated,omitempty"`
	// UncheckedColumns are columns left as they were because they were empty in all the
	// rows their type is found from, while their later cells hold personal data.
	UncheckedColumns []UncheckedColumn `json:"uncheckedColumns,omitempty"`
}

// UncheckedColumn is one entry of ProcessResult.UncheckedColumns: no values, only counts.
type UncheckedColumn struct {
	Sheet      string   `json:"sheet"`
	Column     int      `json:"column"` // 1-based
	Header     string   `json:"header"`
	Cells      int      `json:"cells"`   // checked cells with PII
	Checked    int      `json:"checked"` // non-empty cells checked
	Categories []string `json:"categories"`
}

// KeyFileInfo holds metadata and validation status of a .depmap key container.
type KeyFileInfo struct {
	Path             string `json:"path"`
	OriginalFileName string `json:"originalFileName"`
	CreatedAt        string `json:"createdAt"`
	RecordsCount     int    `json:"recordsCount"`
	Valid            bool   `json:"valid"`
	Error            string `json:"error,omitempty"`
}

// RestoreResult holds the outcome of a reverse depersonalization run.
type RestoreResult struct {
	Success       bool   `json:"success"`
	InputPath     string `json:"inputPath"`
	KeyPath       string `json:"keyPath"`
	OutputPath    string `json:"outputPath"`
	RestoredCells int    `json:"restoredCells"`
	DurationMs    int64  `json:"durationMs"`
	Error         string `json:"error,omitempty"`
}

// PasswordValidationResult represents the evaluation of key password against the security policy.
type PasswordValidationResult struct {
	Valid        bool     `json:"valid"`
	Score        int      `json:"score"`
	Errors       []string `json:"errors"`
	MinLength    bool     `json:"minLength"`
	HasUppercase bool     `json:"hasUppercase"`
	HasLowercase bool     `json:"hasLowercase"`
	HasDigit     bool     `json:"hasDigit"`
	HasSpecial   bool     `json:"hasSpecial"`
	OnlyLatin    bool     `json:"onlyLatin"`
}
