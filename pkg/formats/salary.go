package formats

import "strings"

// salaryHeaderStems mark pay columns. Pay cannot be told from other numbers by
// value, so the header is the only automatic signal; anything it misses the
// user hides by hand with the "Скрыть целиком" column mode.
var salaryHeaderStems = []string{
	"оклад", "зарплат", "заработн", "з/п", "з.п", "зарпл",
	"начисл", "к выплате", "к перечислению", "удержано", "удержания",
	"преми", "бонус", "вознагражд", "надбавк", "доплат",
	"тарифн", "часовая ставка", "дневная ставка", "ставка оплат",
	"доход", "компенсац", "материальная помощь", "отпускн", "больничн",
	"salary", "wage", "bonus", "compensation", "payroll", "income", "remuneration",
}

// salaryHeaderVetoes are label columns next to pay ("Вид начисления", "Код дохода"),
// whose values are names of pay items, not amounts.
var salaryHeaderVetoes = []string{
	"вид ", "тип ", "статья", "наименован", "назначени", "описани", "комментари",
	"премиум", "premium", "налог", "ндс", "ндфл", "доходност",
	"способ", "статус", "форма оплат", "порядок",
}

func isSalaryHeader(h string) bool {
	if h == "" || isCompetencySentence(h) || isGradeHeader(h) {
		return false
	}
	padded := h + " "
	for _, v := range salaryHeaderVetoes {
		if strings.HasPrefix(padded, v) || strings.Contains(padded, " "+v) {
			return false
		}
	}
	if hasAnyWord(h, "код", "code", "вид", "тип", "type") {
		return false
	}
	if hasAnyWord(h, "зп", "фот", "оплата", "оплаты", "pay") {
		return true
	}
	for _, s := range salaryHeaderStems {
		if strings.Contains(h, s) {
			return true
		}
	}
	return false
}
