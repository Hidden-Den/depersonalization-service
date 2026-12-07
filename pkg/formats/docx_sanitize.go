package formats

import (
	"bytes"
	"encoding/xml"
	"regexp"
	"strings"
)

var (
	reDocxCorePropElem = regexp.MustCompile(`(?s)<((?:dc|cp|dcterms):(?:creator|lastModifiedBy|title|subject|description|keywords|category|contentStatus))(\b[^>]*)>.*?</(?:dc|cp|dcterms):(?:creator|lastModifiedBy|title|subject|description|keywords|category|contentStatus)>`)
	reDocxAppPropElem  = regexp.MustCompile(`(?s)<(Template|Manager|Company|HyperlinkBase)(\b[^>]*)>.*?</(?:Template|Manager|Company|HyperlinkBase)>`)
	reDocxCustomValue  = regexp.MustCompile(`(?s)<(vt:[a-zA-Z0-9_]+)(\b[^>]*)>.*?</vt:[a-zA-Z0-9_]+>`)
	reDocxAuthorAttr   = regexp.MustCompile(`(\b(?:w|w15):author=)"[^"]*"`)
	reDocxInitialsAttr = regexp.MustCompile(`(\bw:initials=)"[^"]*"`)
	reDocxUserIDAttr   = regexp.MustCompile(`(\bw15:userId=)"[^"]*"`)
	reDocxInstrText    = regexp.MustCompile(`(?s)(<w:instrText\b[^>]*>)(.*?)(</w:instrText>)`)
	reDocxMailtoURL    = regexp.MustCompile(`(?i)mailto:[^\s"<>]+`)
	reDocxTelURL       = regexp.MustCompile(`(?i)tel:[^\s"<>]+`)
	reDocxRelTag       = regexp.MustCompile(`(?s)<Relationship\b[^>]*?/?>`)
	reDocxRelTarget    = regexp.MustCompile(`\bTarget="([^"]*)"`)
	reDocxRelModeExt   = regexp.MustCompile(`\s+\bTargetMode="External"`)
)

func sanitizeDocxCoreProps(data []byte) []byte {
	return reDocxCorePropElem.ReplaceAll(data, []byte("<$1$2></$1>"))
}

func sanitizeDocxAppProps(data []byte) []byte {
	return reDocxAppPropElem.ReplaceAll(data, []byte("<$1$2></$1>"))
}

func sanitizeDocxCustomProps(data []byte) []byte {
	return reDocxCustomValue.ReplaceAll(data, []byte("<$1$2></$1>"))
}

func sanitizeDocxPeopleXML(data []byte) []byte {
	out := reDocxAuthorAttr.ReplaceAll(data, []byte(`${1}"Автор"`))
	out = reDocxUserIDAttr.ReplaceAll(out, []byte(`${1}""`))
	return out
}

func sanitizeDocxAuthorsAndHyperlinks(data []byte, stripEmail, stripPhone bool) []byte {
	out := reDocxAuthorAttr.ReplaceAll(data, []byte(`${1}"Автор"`))
	out = reDocxInitialsAttr.ReplaceAll(out, []byte(`${1}"А"`))
	if !stripEmail && !stripPhone {
		return out
	}
	return reDocxInstrText.ReplaceAllFunc(out, func(m []byte) []byte {
		sub := reDocxInstrText.FindSubmatch(m)
		if len(sub) != 4 {
			return m
		}
		inner := string(sub[2])
		if stripEmail {
			inner = reDocxMailtoURL.ReplaceAllString(inner, "#")
		}
		if stripPhone {
			inner = reDocxTelURL.ReplaceAllString(inner, "#")
		}
		var b bytes.Buffer
		b.Write(sub[1])
		b.WriteString(inner)
		b.Write(sub[3])
		return b.Bytes()
	})
}

func sanitizeDocxRels(data []byte, stripEmail, stripPhone bool) []byte {
	if !stripEmail && !stripPhone {
		return data
	}
	return reDocxRelTag.ReplaceAllFunc(data, func(tag []byte) []byte {
		m := reDocxRelTarget.FindSubmatch(tag)
		if len(m) != 2 {
			return tag
		}
		target := string(m[1])
		lower := strings.ToLower(target)
		shouldStrip := (stripEmail && strings.HasPrefix(lower, "mailto:")) ||
			(stripPhone && strings.HasPrefix(lower, "tel:"))
		if !shouldStrip {
			return tag
		}
		updated := reDocxRelTarget.ReplaceAll(tag, []byte(`Target="#"`))
		updated = reDocxRelModeExt.ReplaceAll(updated, nil)
		return updated
	})
}

func docxTextTagReplacement(isDelText bool, newText string) []byte {
	tag := "w:t"
	if isDelText {
		tag = "w:delText"
	}
	if newText == "" {
		return []byte("<" + tag + "></" + tag + ">")
	}
	var escBuf bytes.Buffer
	_ = xml.EscapeText(&escBuf, []byte(newText))
	return []byte("<" + tag + ` xml:space="preserve">` + escBuf.String() + "</" + tag + ">")
}
