package anonymizer

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
)

// TokenType represents a classified personal data category for semantic tokens.
type TokenType string

const (
	TokenFIO        TokenType = "ФИО"
	TokenLastName   TokenType = "Фамилия"
	TokenFirstName  TokenType = "Имя"
	TokenPatronymic TokenType = "Отчество"
	TokenPassport   TokenType = "Паспорт"
	TokenSNILS      TokenType = "СНИЛС"
	TokenINN        TokenType = "ИНН"
	TokenPhone      TokenType = "Тел"
	TokenEmail      TokenType = "Email"
	TokenAddress    TokenType = "Адрес"
	TokenCard       TokenType = "Карта"
	TokenDate       TokenType = "Дата"
	TokenEmployeeID TokenType = "Табель"
	TokenGrade      TokenType = "Грейд"
	TokenOMS        TokenType = "ОМС"
	TokenIDDoc      TokenType = "Документ"
	TokenOGRNIP     TokenType = "ОГРНИП"
	TokenVehicle    TokenType = "Авто"
	TokenNetID      TokenType = "Сеть"
	TokenAccount    TokenType = "Ник"
	TokenSpecial    TokenType = "Спец"
	TokenSalary     TokenType = "Зарплата"
	TokenHidden     TokenType = "Скрыто"
	TokenBankAcct   TokenType = "Счёт"
)

// unorderedTokenTypes hold categories with only a handful of distinct values
// (a company has ten grades, a few disability groups). A sequence number in
// order of first appearance would give the value away whenever the file is
// sorted or one person's value is known, so these get a keyed, unordered number.
var unorderedTokenTypes = map[TokenType]bool{
	TokenGrade:   true,
	TokenSpecial: true,
	// A file sorted by pay would otherwise number the tokens in pay order.
	TokenSalary: true,
	// Hand-hidden columns can hold anything, including short ordered scales.
	TokenHidden: true,
}

const (
	unorderedMin  = 1000
	unorderedSpan = 9000 // numbers 1000–9999
)

type tokenKey struct {
	tokenType TokenType
	original  string
}

// TokenSession manages deterministic, sequence-based semantic tokens for a de-identification run.
type TokenSession struct {
	salt     string
	mu       sync.Mutex
	counters map[TokenType]int
	cache    map[tokenKey]string
	used     map[TokenType]map[int]bool
}

// NewTokenSession creates an initialized TokenSession for generating unique DLP-immune tokens.
func NewTokenSession(salt string) *TokenSession {
	return &TokenSession{
		salt:     salt,
		counters: make(map[TokenType]int),
		cache:    make(map[tokenKey]string),
		used:     make(map[TokenType]map[int]bool),
	}
}

// GenerateToken deterministically generates or retrieves a unique semantic token for an original value.
func (ts *TokenSession) GenerateToken(tokenType TokenType, original string) string {
	trimmed := strings.TrimSpace(original)
	if trimmed == "" {
		return original
	}

	ts.mu.Lock()
	defer ts.mu.Unlock()

	cacheKey := tokenKey{tokenType, trimmed}
	if existing, ok := ts.cache[cacheKey]; ok {
		return existing
	}

	var idx int
	if unorderedTokenTypes[tokenType] {
		idx = ts.unorderedIndex(tokenType, trimmed)
	} else {
		ts.counters[tokenType]++
		idx = ts.counters[tokenType]
	}

	token := fmt.Sprintf("[%s_%04d]", tokenType, idx)
	// The value may be a substring of a whole cell or document; do not keep that alive.
	cacheKey.original = strings.Clone(trimmed)
	ts.cache[cacheKey] = token
	return token
}

// unorderedIndex derives a 4-digit number from HMAC-SHA256 over the session salt,
// so the number says nothing about the value or its position in the file.
// The processing salt is random per run unless the user supplies one.
// Collisions move to the next free number. Caller holds ts.mu.
func (ts *TokenSession) unorderedIndex(tokenType TokenType, value string) int {
	used := ts.used[tokenType]
	if used == nil {
		used = make(map[int]bool)
		ts.used[tokenType] = used
	}
	if len(used) >= unorderedSpan {
		ts.counters[tokenType]++
		return unorderedMin + unorderedSpan + ts.counters[tokenType]
	}
	mac := hmac.New(sha256.New, []byte(ts.salt))
	mac.Write([]byte(tokenType))
	mac.Write([]byte{0})
	mac.Write([]byte(value))
	n := int(binary.BigEndian.Uint64(mac.Sum(nil)[:8]) % unorderedSpan)
	for used[unorderedMin+n] {
		n = (n + 1) % unorderedSpan
	}
	used[unorderedMin+n] = true
	return unorderedMin + n
}
