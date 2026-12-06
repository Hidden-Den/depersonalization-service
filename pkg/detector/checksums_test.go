package detector

import (
	"testing"
	"time"
)

func TestSNILSValidation(t *testing.T) {
	// Valid SNILS with correct modulo 101 checksum
	validSNILS := "112-233-445 95"
	if !ValidateSNILS(validSNILS) {
		t.Fatalf("expected %s to be valid", validSNILS)
	}
	invalidSNILS := "112-233-445 00"
	if ValidateSNILS(invalidSNILS) {
		t.Fatalf("expected %s to be invalid", invalidSNILS)
	}

	// Edge cases
	if ValidateSNILS("") {
		t.Fatalf("expected empty string to be invalid SNILS")
	}
	if ValidateSNILS("12345") {
		t.Fatalf("expected short string to be invalid SNILS")
	}
	// SNILS <= 001001998 is valid without checksum check
	if !ValidateSNILS("001-001-998 00") {
		t.Fatalf("expected SNILS <= 001001998 to be valid")
	}
}

func TestINN12Validation(t *testing.T) {
	// Valid 12-digit Russian personal INN with official weights
	validINN := "500100732259"
	if !ValidateINN12(validINN) {
		t.Fatalf("expected %s to be valid INN-12", validINN)
	}
	invalidINN := "500100732250"
	if ValidateINN12(invalidINN) {
		t.Fatalf("expected %s to be invalid INN-12", invalidINN)
	}

	// Edge cases
	if ValidateINN12("") {
		t.Fatalf("expected empty string to be invalid INN-12")
	}
	if ValidateINN12("50010073225") {
		t.Fatalf("expected 11-digit string to be invalid INN-12")
	}
	if ValidateINN12("5001007322590") {
		t.Fatalf("expected 13-digit string to be invalid INN-12")
	}
}

func TestCardValidation(t *testing.T) {
	// The number from user document that falsely triggered bank card
	userAppId := "4612525897100570"
	if ValidateCardNumber(userAppId) {
		t.Fatalf("expected user app-id %s to be INVALID as a bank card", userAppId)
	}
	if ValidateCardLuhn(userAppId) {
		t.Fatalf("expected user app-id %s to fail Luhn checksum", userAppId)
	}

	// Valid card numbers
	validVisa := "4532015112830366"
	if !ValidateCardNumber(validVisa) {
		t.Fatalf("expected valid Visa %s to pass", validVisa)
	}
	validMir := "2200 0000 0000 0004" // 2200000000000004: Luhn sum 10 -> valid
	if !ValidateCardNumber(validMir) {
		t.Fatalf("expected valid Mir %s to pass", validMir)
	}
	validAmex := "378282246310005" // 15 digits Amex
	if !ValidateCardNumber(validAmex) {
		t.Fatalf("expected valid Amex %s to pass", validAmex)
	}
	validVisa13 := "4000000000006" // 13 digits Visa
	if !ValidateCardNumber(validVisa13) {
		t.Fatalf("expected valid 13-digit Visa %s to pass", validVisa13)
	}

	// Invalid prefix or short length
	if ValidateCardNumber("1234567890123456") {
		t.Fatalf("expected unknown prefix to be invalid card")
	}
	if ValidateCardNumber("4532") {
		t.Fatalf("expected short number to be invalid card")
	}
}

func TestCleanDigits_ASCIIOnlyAndZeroSNILSRejected(t *testing.T) {
	if got := CleanDigits("٠١٢٣٤٥٦٧٨٩-123"); got != "123" {
		t.Fatalf("expected non-ASCII Unicode digits to be ignored, got %q", got)
	}
	if ValidateSNILS("000-000-000 00") {
		t.Fatalf("expected all-zero SNILS 000-000-000 00 to be invalid")
	}
}

func TestOGRNIPValidation(t *testing.T) {
	valid := []string{
		"319774600123453", // rem=3 -> 3
		"320508100987653", // rem=3 -> 3
		"321784700543216", // rem=6 -> 6
		"318665800112239", // rem=9 -> 9
		"319774600123520", // rem=10 -> 0
		"319774600123531", // rem=11 -> 1
		"319774600123542", // rem=12 -> 2
	}
	for _, v := range valid {
		if !ValidateOGRNIP(v) {
			t.Fatalf("expected OGRNIP %s to be valid", v)
		}
	}

	invalid := []string{
		"",
		"1027700132195",    // 13-digit legal entity OGRN
		"319774600123450",  // wrong control digit
		"31977460012345",   // 14 digits
		"3197746001234530", // 16 digits
		"519774600123451",  // does not start with '3'
	}
	for _, inv := range invalid {
		if ValidateOGRNIP(inv) {
			t.Fatalf("expected %q to be invalid OGRNIP", inv)
		}
	}
}

func TestValidatePassportSeries(t *testing.T) {
	origNow := nowFunc
	t.Cleanup(func() { nowFunc = origNow })
	nowFunc = func() time.Time {
		return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	}

	valid := []string{"4510", "45 10", "4597", "4599", "4500", "4526", "0105"}
	for _, s := range valid {
		if !ValidatePassportSeries(s) {
			t.Errorf("ValidatePassportSeries(%q) = false, want true", s)
		}
	}

	invalid := []string{"", "451", "45101", "0099", "0010", "4527", "1234", "4596", "4534"}
	for _, s := range invalid {
		if ValidatePassportSeries(s) {
			t.Errorf("ValidatePassportSeries(%q) = true, want false", s)
		}
	}

	nowFunc = func() time.Time {
		return time.Date(2030, 1, 15, 0, 0, 0, 0, time.UTC)
	}
	if !ValidatePassportSeries("4529") {
		t.Errorf("expected 4529 valid in 2030")
	}
	if ValidatePassportSeries("4531") {
		t.Errorf("expected 4531 invalid in 2030")
	}

	nowFunc = func() time.Time {
		return time.Date(1998, 6, 1, 0, 0, 0, 0, time.UTC)
	}
	if !ValidatePassportSeries("4597") || !ValidatePassportSeries("4598") {
		t.Errorf("expected 4597 and 4598 valid in 1998")
	}
	if ValidatePassportSeries("4599") || ValidatePassportSeries("4500") {
		t.Errorf("expected 4599 and 4500 invalid in 1998")
	}

	nowFunc = func() time.Time {
		return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	if !ValidatePassportSeries("4599") || !ValidatePassportSeries("4500") {
		t.Errorf("expected 4599 and 4500 valid in 2000")
	}
	if ValidatePassportSeries("4501") {
		t.Errorf("expected 4501 invalid in 2000")
	}

	nowFunc = func() time.Time {
		return time.Date(1996, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	if ValidatePassportSeries("4597") {
		t.Errorf("expected 4597 invalid in 1996")
	}
}
