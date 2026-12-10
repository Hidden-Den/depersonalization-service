package anonymizer

import (
	"regexp"
	"sort"
	"strconv"
	"testing"
)

func TestTokenSession_GenerateToken_FormattingAndDLPImmunity(t *testing.T) {
	ts := NewTokenSession("test-salt")

	fio1 := ts.GenerateToken(TokenFIO, "Иванов Иван Иванович")
	fio2 := ts.GenerateToken(TokenFIO, "Иванов Иван Иванович")
	fio3 := ts.GenerateToken(TokenFIO, "Петров Петр Петрович")

	if fio1 != "[ФИО_0001]" {
		t.Fatalf("expected [ФИО_0001], got %s", fio1)
	}
	if fio2 != fio1 {
		t.Fatalf("expected deterministic token for identical original value, got %s != %s", fio2, fio1)
	}
	if fio3 != "[ФИО_0002]" {
		t.Fatalf("expected [ФИО_0002], got %s", fio3)
	}

	pass := ts.GenerateToken(TokenPassport, "4508 123456")
	if pass != "[Паспорт_0001]" {
		t.Fatalf("expected [Паспорт_0001], got %s", pass)
	}

	// Verify passport regex does NOT match token
	rePassport := regexp.MustCompile(`^\d{2}\s?\d{2}\s?\d{6}$`)
	if rePassport.MatchString(pass) {
		t.Fatalf("token %s must not match passport regex", pass)
	}

	// Verify phone regex does NOT match token
	phone := ts.GenerateToken(TokenPhone, "+7 916 123-45-67")
	rePhone := regexp.MustCompile(`^(\+7|8)\s?\(?9\d{2}\)?\s?\d{3}-?\d{2}-?\d{2}$`)
	if rePhone.MatchString(phone) {
		t.Fatalf("token %s must not match phone regex", phone)
	}

	// Verify employee ID and grade tokens
	emp := ts.GenerateToken(TokenEmployeeID, "824988")
	if emp != "[Табель_0001]" {
		t.Fatalf("expected [Табель_0001], got %s", emp)
	}

	grade := ts.GenerateToken(TokenGrade, "15")
	if !regexp.MustCompile(`^\[Грейд_\d{4}\]$`).MatchString(grade) || grade == "[Грейд_0001]" {
		t.Fatalf("expected an unordered 4-digit grade token, got %s", grade)
	}

	patronymic := ts.GenerateToken(TokenPatronymic, "Иванович")
	if patronymic != "[Отчество_0001]" {
		t.Fatalf("expected [Отчество_0001], got %s", patronymic)
	}

	m8Cases := []struct {
		typ  TokenType
		val  string
		want string
	}{
		{TokenOMS, "7754310891000465", "[ОМС_0001]"},
		{TokenIDDoc, "75 1234567", "[Документ_0001]"},
		{TokenOGRNIP, "304500116000157", "[ОГРНИП_0001]"},
		{TokenVehicle, "А123ВС 777", "[Авто_0001]"},
		{TokenNetID, "192.168.10.25", "[Сеть_0001]"},
		{TokenAccount, "@ivan_petrov88", "[Ник_0001]"},
	}
	for _, tc := range m8Cases {
		if got := ts.GenerateToken(tc.typ, tc.val); got != tc.want {
			t.Fatalf("GenerateToken(%s, %q) = %q, want %q", tc.typ, tc.val, got, tc.want)
		}
	}
}

func TestTokenSession_UnorderedGradeTokens(t *testing.T) {
	grades := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
	reTok := regexp.MustCompile(`^\[Грейд_(\d{4})\]$`)

	ts := NewTokenSession("run-salt-a")
	seen := map[string]bool{}
	var nums []int
	for _, g := range grades {
		tok := ts.GenerateToken(TokenGrade, g)
		m := reTok.FindStringSubmatch(tok)
		if m == nil {
			t.Fatalf("grade %s: bad token %s", g, tok)
		}
		if seen[tok] {
			t.Fatalf("grade %s: token %s reused for another value", g, tok)
		}
		seen[tok] = true
		n, _ := strconv.Atoi(m[1])
		nums = append(nums, n)
		if again := ts.GenerateToken(TokenGrade, " "+g+" "); again != tok {
			t.Fatalf("grade %s: second call gave %s, want %s", g, again, tok)
		}
	}
	if sort.IntsAreSorted(nums) {
		t.Fatalf("grade numbers follow the order of the values: %v", nums)
	}

	other := NewTokenSession("run-salt-b")
	same := 0
	for _, g := range grades {
		if other.GenerateToken(TokenGrade, g) == ts.GenerateToken(TokenGrade, g) {
			same++
		}
	}
	if same == len(grades) {
		t.Fatal("grade tokens must depend on the session salt")
	}

	// Special categories have few values too.
	if tok := ts.GenerateToken(TokenSpecial, "J45.0"); !regexp.MustCompile(`^\[Спец_\d{4}\]$`).MatchString(tok) || tok == "[Спец_0001]" {
		t.Fatalf("special category token not unordered: %s", tok)
	}
}
