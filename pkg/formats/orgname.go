package formats

import (
	"regexp"
	"strings"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// reEntrepreneurName finds the person's name in a sole-proprietor name:
// "ИП Иванов Иван Иванович", "ИП «Петров П.П.»", "Индивидуальный предприниматель Сидорова".
// A sole proprietor is a natural person, so the name is personal data even in
// a column of organizations; "ООО «Ромашка»" stays as it is.
var reEntrepreneurName = regexp.MustCompile(
	`(?:^|[^\p{L}\p{N}_])(?i:ип|и\.\s?п\.|индивидуальн(?:ый|ого|ому|ым|ом)\s+предпринимател(?:ь|я|ю|ем|е)|глава\s+(?:кфх|к\(ф\)х))` +
		`(?:\s+|\s*["«“„']\s*)` +
		`([А-ЯЁ][а-яёА-ЯЁ]+(?:-[А-ЯЁ][а-яёА-ЯЁ]+)?(?:\s+[А-ЯЁ]\.\s*(?:[А-ЯЁ]\.)?|(?:\s+[А-ЯЁ][а-яёА-ЯЁ]+){0,2}))`)

func containsEntrepreneurName(s string) bool {
	return reEntrepreneurName.MatchString(s)
}

func hasAnySample(samples []string, fn func(string) bool) bool {
	for _, s := range samples {
		if fn(s) {
			return true
		}
	}
	return false
}

// isOrgNameHeader recognises counterparty and organization name columns.
func isOrgNameHeader(h string) bool {
	if hasAnyWord(h, "инн", "огрн", "кпп", "код", "id", "тип", "вид", "статус", "форма") {
		return false
	}
	for _, s := range []string{
		"контрагент", "организац", "поставщик", "подрядчик", "заказчик", "покупател",
		"компания", "юрлиц", "юр. лиц", "юридическое лицо", "работодател", "арендатор", "арендодател",
		"counterparty", "company", "organization", "organisation", "vendor", "supplier", "contractor",
	} {
		if strings.Contains(h, s) {
			return true
		}
	}
	return false
}

// replaceEntrepreneurNames tokenizes only sole-proprietor names in val.
func replaceEntrepreneurNames(ts *anonymizer.TokenSession, val string, dm *depmap.DepMap) (string, bool) {
	locs := reEntrepreneurName.FindAllStringSubmatchIndex(val, -1)
	if len(locs) == 0 {
		return val, false
	}
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		start, end := loc[2], loc[3]
		name := strings.TrimSpace(val[start:end])
		b.WriteString(val[last:start])
		token := ts.GenerateToken(anonymizer.TokenFIO, name)
		if dm != nil {
			dm.Put(token, name)
		}
		b.WriteString(token)
		last = start + len(name)
	}
	b.WriteString(val[last:])
	return b.String(), true
}

func isLegalEntityINN(val string) bool {
	d := strings.TrimSpace(val)
	if len(d) != 10 {
		return false
	}
	for _, r := range d {
		if r < '0' || r > '9' {
			return false
		}
	}
	return detector.ValidateINN10(d)
}
