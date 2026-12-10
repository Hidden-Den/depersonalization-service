package formats

import (
	"strings"

	"dep_service/pkg/detector"
)

// personalAccountPrefixes are the balance accounts of the Bank of Russia chart that
// belong to people: current accounts of residents (40817) and non-residents (40820),
// sole proprietors (40802) and deposits (423, 426). Accounts of organizations (405–407),
// correspondent accounts of banks (30101) and the like are not personal data.
var personalAccountPrefixes = []string{"40817", "40820", "40802", "423", "426"}

// isPersonalAccount reports a 20-digit bank account that belongs to a person.
func isPersonalAccount(digits string) bool {
	if len(digits) != 20 {
		return false
	}
	for _, p := range personalAccountPrefixes {
		if strings.HasPrefix(digits, p) {
			return true
		}
	}
	return false
}

// dropOrganizationNumbers removes matches that identify an organization, not a person:
// a 10-digit INN (legal entity) and a 20-digit account that is not a personal one.
// Tables keep their column typing; this applies to search inside text.
func dropOrganizationNumbers(matches []detector.TextMatch) []detector.TextMatch {
	kept := matches[:0]
	for _, m := range matches {
		d := detector.CleanDigits(m.Value)
		switch m.EntityType {
		case detector.EntityINN:
			if len(d) == 10 {
				continue
			}
		case detector.EntityCard:
			if len(d) == 20 && !isPersonalAccount(d) {
				continue
			}
		}
		kept = append(kept, m)
	}
	return kept
}
