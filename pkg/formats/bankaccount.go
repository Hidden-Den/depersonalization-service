package formats

import "strings"

// isBankAccountHeader recognises bank account columns. A bare "Счёт" or
// "Номер счёта" is left alone: it is as often an invoice as an account.
func isBankAccountHeader(h string) bool {
	if !strings.Contains(h, "сч") && !hasWord(h, "account") && !strings.Contains(h, "р/с") && !strings.Contains(h, "л/с") {
		return false
	}
	return strings.Contains(h, "расчетн") || strings.Contains(h, "расчётн") ||
		strings.Contains(h, "лицев") || strings.Contains(h, "банковск") ||
		strings.Contains(h, "р/с") || strings.Contains(h, "л/с") ||
		strings.Contains(h, "счет для зачисл") || strings.Contains(h, "счёт для зачисл") ||
		strings.Contains(h, "bank account")
}

// isBankAccountNumber reports a 20-digit Russian bank account number.
func isBankAccountNumber(val string) bool {
	digits := 0
	for _, r := range strings.TrimSpace(val) {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == ' ' || r == '-' || r == '.':
		default:
			return false
		}
	}
	return digits == 20
}
