package detector

import "regexp"

const vehiclePlateLetters = `АВЕКМНОРСТУХавекмнорстухABEKMHOPCTYXabekmhopctyx`

// OGRNIP and vehicle identifier (Russian license plate, VIN) regular expressions (M8).
var (
	// ReOGRNIP15 matches an unprefixed 15-digit OGRNIP candidate starting with '3' (validated by ValidateOGRNIP).
	ReOGRNIP15 = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(3\d{14})`)

	// ReOGRNIPPrefixed matches a 15-digit OGRNIP explicitly introduced by "ОГРНИП" / "OGRNIP".
	ReOGRNIPPrefixed = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:ОГРНИП|OGRNIP)(?:[ \t:№\-–—]+(?:(?:номер|№|N|no\.?)[ \t:№\-–—]+)*|[ \t]*[:№]\s*)(\d{15})`)

	// ReVehiclePlate matches standard Russian vehicle registration plates (1 letter, 3 digits,
	// 2 letters, 2-3 region digits) using Cyrillic letters and visually identical Latin counterparts.
	ReVehiclePlate = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])([` + vehiclePlateLetters + `]\d{3}[` + vehiclePlateLetters + `]{2}[ \t]?\d{2,3})`)

	reVehiclePlateExact = regexp.MustCompile(`^[` + vehiclePlateLetters + `]\d{3}[` + vehiclePlateLetters + `]{2}[ \t]?\d{2,3}$`)

	// ReVehicleVINPrefixed matches a 17-character VIN only when preceded by an explicit cue
	// ("VIN", "VIN-код", "идентификационный номер ТС") so hashes and arbitrary IDs never trigger.
	ReVehicleVINPrefixed = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:VIN(?:-?код)?|идентификационный\s+номер(?:\s+транспортного\s+средства(?:\s*\(VIN\))?|\s+ТС(?:\s*\(VIN\))?|\s*\(VIN\)|\s+VIN))(?:[ \t:№\-–—]+(?:(?:номер|№|N|no\.?)[ \t:№\-–—]+)*|[ \t]*[:№]\s*)([A-HJ-NPR-Za-hj-npr-z0-9]{17})`)
)

// IsVehiclePlate reports whether the entire trimmed string matches a Russian vehicle license plate format.
func IsVehiclePlate(s string) bool {
	return reVehiclePlateExact.MatchString(s)
}

// IsVehicleVINValid verifies that a 17-character VIN excludes I/O/Q and contains both letters and digits.
func IsVehicleVINValid(s string) bool {
	if len(s) != 17 {
		return false
	}
	hasLetter := false
	hasDigit := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'):
			upper := c &^ 0x20
			if upper == 'I' || upper == 'O' || upper == 'Q' {
				return false
			}
			hasLetter = true
		default:
			return false
		}
	}
	return hasLetter && hasDigit
}
