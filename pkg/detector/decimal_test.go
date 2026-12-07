package detector

import "testing"

func TestDecimalNumberIsNotPersonalData(t *testing.T) {
	// The digits after the point pass the checksums of INN and SNILS.
	for _, digits := range []string{"7707083893", "500100732259", "11223344595"} {
		if len(FindTextMatches(digits)) == 0 {
			t.Errorf("%s alone must be found", digits)
		}
		for _, text := range []string{"83." + digits, "-0," + digits, " 12." + digits + "E-05 ", "1." + digits} {
			if got := FindTextMatches(text); len(got) != 0 {
				t.Errorf("%q: %v", text, got)
			}
		}
		for _, text := range []string{"п. 3." + digits, "ИНН." + digits, "." + digits, "12. " + digits, "1.2." + digits} {
			if len(FindTextMatches(text)) == 0 {
				t.Errorf("%q must still be found", text)
			}
		}
	}
}
