package formats

import (
	"bytes"
	"errors"
	"strings"
)

// extractPDFRawTextAndPageCount parses the PDF object structure, determines page count,
// and extracts all text content from content streams with CMap decoding.
func extractPDFRawTextAndPageCount(pdfBytes []byte) (int, string, error) {
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		return 0, "", errors.New("invalid PDF: missing %PDF- header")
	}

	objects, _, err := parsePDF(pdfBytes)
	if err != nil {
		return 0, "", err
	}

	objMap := make(map[int]*pdfObject, len(objects))
	for i := range objects {
		objMap[objects[i].ID] = &objects[i]
	}

	pageTree := getPDFPageTree(pdfBytes, objMap, objects)
	pageCount := len(pageTree)
	if pageCount == 0 {
		pageCount = 1
	}

	fontCMaps, defaultCMap := extractFontCMaps(objMap)

	var sb strings.Builder
	for i := range objects {
		if sb.Len() >= maxExtractedPDFText {
			break
		}
		appendContentStreamText(&sb, &objects[i], fontCMaps, defaultCMap)
	}

	return pageCount, strings.TrimSpace(sb.String()), nil
}
