//go:build ignore

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type expectItem struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type docLabels struct {
	Expect []expectItem `json:"expect"`
	Forbid []string     `json:"forbid,omitempty"`
}

type docSpec struct {
	Name  string
	Build func() (string, docLabels)
}

type docBuilder struct {
	buf    strings.Builder
	expect []expectItem
	forbid []string
}

func (b *docBuilder) raw(s string) {
	b.buf.WriteString(s)
}

func (b *docBuilder) tag(typ, val string) {
	b.buf.WriteString(val)
	b.expect = append(b.expect, expectItem{Type: typ, Value: val})
}

func (b *docBuilder) noDetect(s string) {
	b.forbid = append(b.forbid, s)
}

func (b *docBuilder) finish() (string, docLabels) {
	return b.buf.String(), docLabels{
		Expect: b.expect,
		Forbid: b.forbid,
	}
}

func genSNILS(nineDigits string) string {
	if len(nineDigits) != 9 {
		panic("snils seed must have 9 digits")
	}
	sum := 0
	for i := 0; i < 9; i++ {
		sum += int(nineDigits[i]-'0') * (9 - i)
	}
	check := 0
	if sum < 100 {
		check = sum
	} else if sum == 100 || sum == 101 {
		check = 0
	} else {
		rem := sum % 101
		if rem < 100 {
			check = rem
		}
	}
	return fmt.Sprintf("%s-%s-%s %02d", nineDigits[0:3], nineDigits[3:6], nineDigits[6:9], check)
}

func genINN12(tenDigits string) string {
	if len(tenDigits) != 10 {
		panic("inn12 seed must have 10 digits")
	}
	w11 := []int{7, 2, 4, 10, 3, 5, 9, 4, 6, 8}
	w12 := []int{3, 7, 2, 4, 10, 3, 5, 9, 4, 6, 8}
	s11 := 0
	for i := 0; i < 10; i++ {
		s11 += int(tenDigits[i]-'0') * w11[i]
	}
	d11 := (s11 % 11) % 10
	eleven := tenDigits + fmt.Sprintf("%d", d11)
	s12 := 0
	for i := 0; i < 11; i++ {
		s12 += int(eleven[i]-'0') * w12[i]
	}
	d12 := (s12 % 11) % 10
	return eleven + fmt.Sprintf("%d", d12)
}

func genCardGrouped(prefix15 string) string {
	if len(prefix15) != 15 {
		panic("card seed must have 15 digits")
	}
	sum := 0
	alternate := true
	for i := 14; i >= 0; i-- {
		n := int(prefix15[i] - '0')
		if alternate {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		alternate = !alternate
	}
	check := (10 - (sum % 10)) % 10
	full := prefix15 + fmt.Sprintf("%d", check)
	return full[0:4] + " " + full[4:8] + " " + full[8:12] + " " + full[12:16]
}

func genOGRNIP(thirteenDigitsAfter3 string) string {
	if len(thirteenDigitsAfter3) != 13 {
		panic("ogrnip seed must have 13 digits")
	}
	fourteen := "3" + thirteenDigitsAfter3
	var rem int64
	for i := 0; i < 14; i++ {
		rem = (rem*10 + int64(fourteen[i]-'0')) % 13
	}
	return fourteen + fmt.Sprintf("%d", rem%10)
}

func doc01EmploymentContract() (string, docLabels) {
	var b docBuilder
	b.raw("ТРУДОВОЙ ДОГОВОР № 148-ТД\n")
	b.raw("г. Екатеринбург\nДата заключения: ")
	b.tag("DATE", "15.04.2026")
	b.raw("\n\nООО «Северный Контур» в лице генерального директора ")
	b.tag("FIO", "Воронова Сергея Николаевича")
	b.raw(", действующего на основании Устава, именуемое Работодатель, и гражданин ")
	b.tag("FIO", "Петров Михаил Андреевич")
	b.raw(", дата рождения ")
	b.tag("DATE", "19.07.1991")
	b.raw(", паспорт ")
	b.tag("PASSPORT", "6519 440128")
	b.raw(", СНИЛС ")
	b.tag("SNILS", genSNILS("142536475"))
	b.raw(", ИНН ")
	b.tag("INN", genINN12("6671012345"))
	b.raw(", зарегистрированный по адресу: ")
	b.tag("ADDRESS", "г. Екатеринбург, ул. Тенистая, д. 14, кв. 28")
	b.raw(", заключили настоящий договор.\n")
	b.raw("1.1. ")
	b.tag("FIO", "Петров")
	b.raw(" принимается на должность ведущего инженера. Оформление документов курирует начальник отдела кадров ")
	b.tag("FIO", "Ким Алексей Викторович")
	b.raw(" (тел. ")
	b.tag("PHONE", "+7 (900) 111-22-33")
	b.raw(", email: ")
	b.tag("EMAIL", "kim.alexey@example.ru")
	b.raw(").\n1.2. ")
	b.tag("FIO", "Михаил Андреевич")
	b.raw(" обязуется соблюдать регламент. Уведомления направляются ")
	b.tag("FIO", "Петрову")
	b.raw(" на почту ")
	b.tag("EMAIL", "m.petrov91@example.org")
	b.raw(" или телефон ")
	b.tag("PHONE", "+7 (999) 220-41-55")
	b.raw(".\n1.3. Перечисление заработной платы выполняется на карту ")
	b.tag("BANK_CARD", genCardGrouped("220070012345678"))
	b.raw(". Приказ подписывает ")
	b.tag("FIO", "С.Н. Воронов")
	b.raw(", лист ознакомления передаётся ")
	b.tag("FIO", "Ким А.В.")
	b.raw(" и ")
	b.tag("FIO", "М.А. Петрову")
	b.raw(".\n1.4. Секретариат подтверждает, что ")
	b.tag("FIO", "Воронову")
	b.raw(" отчёт направлен; ")
	b.tag("FIO", "Алексей Викторович")
	b.raw(" и ")
	b.tag("FIO", "А.В. Ким")
	b.raw(" сверили табель. Погода спокойная, ")
	b.raw("мороз усилился к вечеру в г. Екатеринбург.\n")
	b.noDetect("мороз усилился")
	b.noDetect("г. Екатеринбург")
	return b.finish()
}

func doc02PDNConsent() (string, docLabels) {
	var b docBuilder
	b.raw("СОГЛАСИЕ НА ОБРАБОТКУ ПЕРСОНАЛЬНЫХ ДАННЫХ\nДата: ")
	b.tag("DATE", "20.05.2026")
	b.raw("\n\nЯ, ")
	b.tag("FIO", "Соколова Елена Дмитриевна")
	b.raw(", паспорт ")
	b.tag("PASSPORT", "4518 773219")
	b.raw(", СНИЛС ")
	b.tag("SNILS", genSNILS("258147369"))
	b.raw(", ИНН ")
	b.tag("INN", genINN12("7701234567"))
	b.raw(", проживающая по адресу: ")
	b.tag("ADDRESS", "г. Самара, ул. Кленовая, д. 7, кв. 19")
	b.raw(", контактный телефон ")
	b.tag("PHONE", "+7 (900) 315-80-12")
	b.raw(", e-mail ")
	b.tag("EMAIL", "elena.sokolova@example.ru")
	b.raw(", даю согласие на обработку данных оператору. Представителем выступает ")
	b.tag("FIO", "Орлов Андрей Викторович")
	b.raw(", ответственным назначена ")
	b.tag("FIO", "Лебедева Ольга Игоревна")
	b.raw(".\n")
	b.raw("Дополнительный канал связи с ")
	b.tag("FIO", "Соколовой")
	b.raw(": мессенджер ")
	b.tag("ACCOUNT", "@elena_sokolova_test")
	b.raw(" и страница ")
	b.tag("ACCOUNT", "https://vk.com/id900123")
	b.raw(".\nОтзыв заявления ")
	b.tag("FIO", "Елена Дмитриевна")
	b.raw(" передаёт ")
	b.tag("FIO", "Лебедевой")
	b.raw(" или ")
	b.tag("FIO", "Орлову")
	b.raw(". Копию заверяет ")
	b.tag("FIO", "А.В. Орлов")
	b.raw(" и ")
	b.tag("FIO", "О.И. Лебедева")
	b.raw(", после чего ")
	b.tag("FIO", "Е.Д. Соколова")
	b.raw(" и ")
	b.tag("FIO", "Андрей Викторович")
	b.raw(" подписывают реестр.\n")
	b.raw("В архиве учтён заказ 98765432100 по г. Самара.\n")
	b.noDetect("98765432100")
	b.noDetect("г. Самара")
	return b.finish()
}

func doc03ClientForm() (string, docLabels) {
	var b docBuilder
	b.raw("АНКЕТА КЛИЕНТА № 742\nДата заполнения: ")
	b.tag("DATE", "03.06.2026")
	b.raw("\n\nКлиент: ")
	b.tag("FIO", "Цой Виктор Олегович")
	b.raw(", дата рождения ")
	b.tag("DATE", "11.11.1987")
	b.raw(", паспорт ")
	b.tag("PASSPORT", "4016 551042")
	b.raw(", ИНН ")
	b.tag("INN", genINN12("7812098765"))
	b.raw(", ОГРНИП ")
	b.tag("OGRNIP", genOGRNIP("2178470012345"))
	b.raw(", СНИЛС ")
	b.tag("SNILS", genSNILS("369258147"))
	b.raw(", адрес регистрации: ")
	b.tag("ADDRESS", "г. Новосибирск, пр. Строителей, д. 22, кв. 5")
	b.raw(", телефон ")
	b.tag("PHONE", "+7 (900) 402-19-88")
	b.raw(", email ")
	b.tag("EMAIL", "v.tsoi.client@example.ru")
	b.raw(".\nБанковская карта для возврата: ")
	b.tag("BANK_CARD", genCardGrouped("453210987654321"))
	b.raw(". Транспортное средство: госномер ")
	b.tag("VEHICLE", "А714МР 154")
	b.raw(", VIN ")
	b.tag("VEHICLE", "XTA210990Y2765432")
	b.raw(".\nПоручитель: ")
	b.tag("FIO", "Бондарь Наталия Сергеевна")
	b.raw(". Менеджер сопровождения: ")
	b.tag("FIO", "Никитин Павел Сергеевич")
	b.raw(".\nПримечание: ")
	b.tag("FIO", "Виктору Олеговичу")
	b.raw(" направлено уведомление; ")
	b.tag("FIO", "В.О. Цой")
	b.raw(" согласовал условия с ")
	b.tag("FIO", "Бондарь")
	b.raw(" и ")
	b.tag("FIO", "П.С. Никитиным")
	b.raw(". Также ")
	b.tag("FIO", "Наталия Сергеевна")
	b.raw(" и ")
	b.tag("FIO", "Никитина")
	b.raw(" подписали акт (")
	b.tag("FIO", "Н.С. Бондарь")
	b.raw(" проверила копии).\n")
	b.noDetect("г. Новосибирск")
	return b.finish()
}

func doc04MedicalExtract() (string, docLabels) {
	var b docBuilder
	b.raw("ВЫПИСКА ИЗ МЕДИЦИНСКОЙ КАРТЫ № 309\nДата выдачи: ")
	b.tag("DATE", "14.07.2026")
	b.raw("\n\nПациент: ")
	b.tag("FIO", "Громов Дмитрий Сергеевич")
	b.raw(", дата рождения ")
	b.tag("DATE", "08.03.1979")
	b.raw(", СНИЛС ")
	b.tag("SNILS", genSNILS("471852963"))
	b.raw(", полис ОМС ")
	b.tag("OMS", "7754 3108 9100 0465")
	b.raw(", адрес проживания: ")
	b.tag("ADDRESS", "г. Пермь, ул. Парковая, д. 31, кв. 12")
	b.raw(", телефон ")
	b.tag("PHONE", "+7 (900) 514-33-09")
	b.raw(".\nОсновной диагноз: ")
	b.tag("SPECIAL", "бронхиальная астма, средней тяжести")
	b.raw(". Код по МКБ-10: ")
	b.tag("SPECIAL", "J45.0")
	b.raw(".\nЛечащий врач: ")
	b.tag("FIO", "Кузнецова Анна Алексеевна")
	b.raw(". Заведующий отделением: ")
	b.tag("FIO", "Белов Игорь Васильевич")
	b.raw(".\nЗаключение: ")
	b.tag("FIO", "Громову")
	b.raw(" рекомендовано наблюдение; повторный приём назначен ")
	b.tag("FIO", "Дмитрию Сергеевичу")
	b.raw(". Выписку подготовила ")
	b.tag("FIO", "Кузнецова")
	b.raw(", утвердил ")
	b.tag("FIO", "И.В. Белов")
	b.raw(". Копия выдана ")
	b.tag("FIO", "Д.С. Громову")
	b.raw("; консультацию провели ")
	b.tag("FIO", "А.А. Кузнецова")
	b.raw(" и ")
	b.tag("FIO", "Белову")
	b.raw(" переданы снимки.\n")
	b.raw("В парке тихо, гром вдалеке и орёл в небе.\n")
	b.noDetect("орёл в небе")
	b.noDetect("гром")
	return b.finish()
}

func doc05AppealLetter() (string, docLabels) {
	var b docBuilder
	b.raw("ОБРАЩЕНИЕ ГРАЖДАНИНА\nДата направления: ")
	b.tag("DATE", "22.07.2026")
	b.raw("\n\nОт заявителя: ")
	b.tag("FIO", "Козлов Артём Валерьевич")
	b.raw(", адрес для ответа: ")
	b.tag("ADDRESS", "г. Казань, ул. Озерная, д. 9, кв. 44")
	b.raw(", телефон ")
	b.tag("PHONE", "+7 (900) 609-77-10")
	b.raw(", email ")
	b.tag("EMAIL", "a.kozlov.test@example.ru")
	b.raw(".\nДля идентификации прилагаю водительское удостоверение ")
	b.tag("ID_DOC", "16 АБ 482910")
	b.raw(" и загранпаспорт ")
	b.tag("ID_DOC", "75 8392014")
	b.raw(".\nОбращение принято оператором ")
	b.tag("FIO", "Мельник Светлана Петровна")
	b.raw(" (канал ")
	b.tag("ACCOUNT", "t.me/melnik_sv_test")
	b.raw(") и передано начальнику смены ")
	b.tag("FIO", "Николаеву Денису Романовичу")
	b.raw(".\n")
	b.tag("FIO", "Козлову")
	b.raw(" присвоен талон; технический аудит показал вход с адреса ")
	b.tag("NET_ID", "192.0.2.45")
	b.raw(" и устройства ")
	b.tag("NET_ID", "02:11:22:33:44:55")
	b.raw(". Ответ готовит ")
	b.tag("FIO", "Светлана Петровна")
	b.raw(", проверяет ")
	b.tag("FIO", "Д.Р. Николаев")
	b.raw(". Дополнительно ")
	b.tag("FIO", "А.В. Козлов")
	b.raw(" уточнил детали у ")
	b.tag("FIO", "Николаева")
	b.raw(" и ")
	b.tag("FIO", "С.П. Мельник")
	b.raw(".\nВ городе г. Казань прошёл дождь, волк вышел на опушку.\n")
	b.noDetect("г. Казань")
	b.noDetect("волк")
	return b.finish()
}

func doc06PowerOfAttorney() (string, docLabels) {
	var b docBuilder
	b.raw("ДОВЕРЕННОСТЬ № 77-АА-9021\nГород Воронеж, дата удостоверения: ")
	b.tag("DATE", "05.08.2026")
	b.raw("\n\nЯ, гражданин РФ ")
	b.tag("FIO", "Романова Татьяна Сергеевна")
	b.raw(", паспорт ")
	b.tag("PASSPORT", "2019 612045")
	b.raw(", СНИЛС ")
	b.tag("SNILS", genSNILS("582963147"))
	b.raw(", ИНН ")
	b.tag("INN", genINN12("3664098712"))
	b.raw(", проживающая по адресу: ")
	b.tag("ADDRESS", "г. Воронеж, ул. Садовая, д. 18, кв. 3")
	b.raw(", настоящей доверенностью уполномочиваю ")
	b.tag("FIO", "Жукова Павла Евгеньевича")
	b.raw(", свидетельство о рождении ")
	b.tag("ID_DOC", "IV-МЮ № 654321")
	b.raw(", ОГРНИП ")
	b.tag("OGRNIP", genOGRNIP("2336680011223"))
	b.raw(", представлять интересы при регистрации автомобиля госномер ")
	b.tag("VEHICLE", "В405КХ 136")
	b.raw(".\n")
	b.tag("FIO", "Романовой")
	b.raw(" разъяснено право отмены поручения; ")
	b.tag("FIO", "Татьяна Сергеевна")
	b.raw(" передаёт документы ")
	b.tag("FIO", "Павлу Евгеньевичу")
	b.raw(". Полномочия подтвердил нотариус ")
	b.tag("FIO", "Зайцев Николай Борисович")
	b.raw(". Подпись ")
	b.tag("FIO", "Т.С. Романовой")
	b.raw(" и ")
	b.tag("FIO", "П.Е. Жукова")
	b.raw(" удостоверил ")
	b.tag("FIO", "Н.Б. Зайцев")
	b.raw("; реестровая запись направлена ")
	b.tag("FIO", "Зайцевым")
	b.raw(".\nВ саду соловей поёт с утра.\n")
	b.noDetect("соловей")
	return b.finish()
}

func doc07MeetingMinutes() (string, docLabels) {
	var b docBuilder
	b.raw("ПРОТОКОЛ ЗАСЕДАНИЯ КОМИССИИ № 19\nДата проведения: ")
	b.tag("DATE", "18.08.2026")
	b.raw("\n\nПредседатель: ")
	b.tag("FIO", "Тихонов Владимир Олегович")
	b.raw(" (")
	b.tag("EMAIL", "v.tikhonov@example.ru")
	b.raw(").\nСекретарь: ")
	b.tag("FIO", "Павлова Марина Викторовна")
	b.raw(" (тел. ")
	b.tag("PHONE", "+7 (900) 711-04-50")
	b.raw(").\nУчастники: ")
	b.tag("FIO", "Фёдоров Константин Ильич")
	b.raw(", ")
	b.tag("FIO", "Григорьев Артём Денисович")
	b.raw(".\n\nПовестка и обсуждение:\n")
	b.raw("1. Слово предоставлено ")
	b.tag("FIO", "Тихонову")
	b.raw(". ")
	b.tag("FIO", "Владимир Олегович")
	b.raw(" предложил поручить аудит ")
	b.tag("FIO", "К.И. Фёдорову")
	b.raw(" и ")
	b.tag("FIO", "Григорьеву")
	b.raw(".\n2. Выступил ")
	b.tag("FIO", "Фёдоров")
	b.raw(": журнал подключений зафиксировал узел ")
	b.tag("NET_ID", "10.24.8.12")
	b.raw(".\n3. Замечания внёс ")
	b.tag("FIO", "Артём Денисович")
	b.raw(" (профиль ")
	b.tag("ACCOUNT", "@a_grigoriev_test")
	b.raw("), после чего ")
	b.tag("FIO", "Павлова")
	b.raw(" оформила итоги. Подписи: ")
	b.tag("FIO", "В.О. Тихонов")
	b.raw(", ")
	b.tag("FIO", "М.В. Павлова")
	b.raw(", ")
	b.tag("FIO", "А.Д. Григорьев")
	b.raw(" и ")
	b.tag("FIO", "Константин Ильич")
	b.raw(".\n")
	return b.finish()
}

func doc08InternalMemo() (string, docLabels) {
	var b docBuilder
	b.raw("СЛУЖЕБНАЯ ЗАПИСКА\nДата: ")
	b.tag("DATE", "02.09.2026")
	b.raw("\nКому: руководителю отдела ")
	b.tag("FIO", "Егоровой Виктории Антоновне")
	b.raw(" (")
	b.tag("EMAIL", "v.egorova@example.ru")
	b.raw(")\nОт: системного администратора ")
	b.tag("FIO", "Сидорова Максима Юрьевича")
	b.raw(" (тел. ")
	b.tag("PHONE", "+7 (900) 810-92-31")
	b.raw(")\n\nДовожу до сведения, что специалист ")
	b.tag("FIO", "Ткачёв Роман Александрович")
	b.raw(" (военный билет ")
	b.tag("ID_DOC", "АВ 7418529")
	b.raw(", мессенджер ")
	b.tag("ACCOUNT", "@r_tkachev_test")
	b.raw(") получил доступ к подсети ")
	b.tag("NET_ID", "10.30.40.0/24")
	b.raw(", IPv6 ")
	b.tag("NET_ID", "2001:db8:10::5")
	b.raw(" и шлюзу ")
	b.tag("NET_ID", "00:1B:44:11:3A:B7")
	b.raw(".\nПрошу ")
	b.tag("FIO", "Викторию Антоновну")
	b.raw(" согласовать заявку для ")
	b.tag("FIO", "Ткачёва")
	b.raw(". Исполнителем назначен ")
	b.tag("FIO", "М.Ю. Сидоров")
	b.raw("; контрольный отчёт примет ")
	b.tag("FIO", "Егорова")
	b.raw(". Дополнительно ")
	b.tag("FIO", "Роман Александрович")
	b.raw(" уведомит ")
	b.tag("FIO", "Сидорова")
	b.raw(" и ")
	b.tag("FIO", "В.А. Егорову")
	b.raw(", а ")
	b.tag("FIO", "Р.А. Ткачёв")
	b.raw(" приложит журнал.\nНа здании закреплён кузнец и парит лебедь над прудом.\n")
	b.noDetect("кузнец")
	b.noDetect("лебедь")
	return b.finish()
}

func doc09CRMExportCSV() (string, docLabels) {
	var b docBuilder
	b.raw("id,client,phone,email,inn,date,comment\n1,")
	b.tag("FIO", "Васильев Илья Олегович")
	b.raw(",")
	b.tag("PHONE", "+7 (900) 901-12-34")
	b.raw(",")
	b.tag("EMAIL", "i.vasiliev@example.ru")
	b.raw(",")
	b.tag("INN", genINN12("5024112233"))
	b.raw(",")
	b.tag("DATE", "10.09.2026")
	b.raw(",\"Договор передан ")
	b.tag("FIO", "Смирновой")
	b.raw(", карта ")
	b.tag("BANK_CARD", genCardGrouped("220033445566778"))
	b.raw("\"\n2,")
	b.tag("FIO", "Смирнова Дарья Алексеевна")
	b.raw(",")
	b.tag("PHONE", "+7 (900) 902-34-56")
	b.raw(",")
	b.tag("EMAIL", "d.smirnova@example.org")
	b.raw(",")
	b.tag("INN", genINN12("5260334455"))
	b.raw(",")
	b.tag("DATE", "11.09.2026")
	b.raw(",\"Запрос от ")
	b.tag("FIO", "Васильева")
	b.raw(" и ")
	b.tag("FIO", "Попова С.Е.")
	b.raw(" обработан, ОГРНИП ")
	b.tag("OGRNIP", genOGRNIP("2452600077889"))
	b.raw("\"\n3,")
	b.tag("FIO", "Попов Станислав Евгеньевич")
	b.raw(",")
	b.tag("PHONE", "+7 (900) 903-56-78")
	b.raw(",")
	b.tag("EMAIL", "s.popov@example.ru")
	b.raw(",")
	b.tag("INN", genINN12("7714556677"))
	b.raw(",")
	b.tag("DATE", "12.09.2026")
	b.raw(",\"Клиент ")
	b.tag("FIO", "Станислав Евгеньевич")
	b.raw(" и куратор ")
	b.tag("FIO", "К.М. Борисова")
	b.raw(" проверили ")
	b.tag("ADDRESS", "г. Тула, ул. Луговая, д. 4, кв. 11")
	b.raw("\"\n4,")
	b.tag("FIO", "Борисова Ксения Михайловна")
	b.raw(",")
	b.tag("PHONE", "+7 (900) 904-78-90")
	b.raw(",")
	b.tag("EMAIL", "k.borisova@example.org")
	b.raw(",")
	b.tag("INN", genINN12("7107889900"))
	b.raw(",")
	b.tag("DATE", "13.09.2026")
	b.raw(",\"Авто ")
	b.tag("VEHICLE", "Е210ТК 71")
	b.raw(", статус направлен ")
	b.tag("FIO", "Борисовой")
	b.raw(", ")
	b.tag("FIO", "И.О. Васильеву")
	b.raw(" и ")
	b.tag("FIO", "Д.А. Смирновой")
	b.raw(".\"\n")
	return b.finish()
}

func doc10LeaseAgreement() (string, docLabels) {
	var b docBuilder
	b.raw("ДОГОВОР АРЕНДЫ ЖИЛОГО ПОМЕЩЕНИЯ № 55\nг. Уфа, дата подписания: ")
	b.tag("DATE", "25.09.2026")
	b.raw("\n\nАрендодатель ")
	b.tag("FIO", "Андреев Кирилл Степанович")
	b.raw(", паспорт ")
	b.tag("PASSPORT", "8017 334912")
	b.raw(", ИНН ")
	b.tag("INN", genINN12("0274112233"))
	b.raw(", ОГРНИП ")
	b.tag("OGRNIP", genOGRNIP("2502740099112"))
	b.raw(", СНИЛС ")
	b.tag("SNILS", genSNILS("693147258"))
	b.raw(", передаёт Арендатору ")
	b.tag("FIO", "Захаровой Юлии Николаевне")
	b.raw(", вид на жительство ")
	b.tag("ID_DOC", "82 4910283")
	b.raw(", телефон ")
	b.tag("PHONE", "+7 (900) 955-61-20")
	b.raw(", email ")
	b.tag("EMAIL", "y.zakharova@example.ru")
	b.raw(", квартиру по адресу: ")
	b.tag("ADDRESS", "г. Уфа, ул. Лесная, д. 25, кв. 64")
	b.raw(".\nПредставителем стороны выступает ")
	b.tag("FIO", "Макаров Пётр Алексеевич")
	b.raw(" (тел. ")
	b.tag("PHONE", "+7 (900) 956-72-30")
	b.raw(").\nОплата аренды перечисляется ")
	b.tag("FIO", "Андрееву")
	b.raw(" на карту ")
	b.tag("BANK_CARD", genCardGrouped("220099887766554"))
	b.raw(". Акт приёма-передачи подписывают ")
	b.tag("FIO", "Юлия Николаевна")
	b.raw(" и ")
	b.tag("FIO", "К.С. Андреев")
	b.raw(". Копия договора направлена ")
	b.tag("FIO", "Захаровой")
	b.raw(" и ")
	b.tag("FIO", "П.А. Макарову")
	b.raw("; ключи выдал ")
	b.tag("FIO", "Макаров")
	b.raw(", расписку получила ")
	b.tag("FIO", "Ю.Н. Захарова")
	b.raw(".\nВ г. Уфа отмечена ясная погода, номер рейса 450.\n")
	b.noDetect("г. Уфа")
	return b.finish()
}

func main() {
	outDir := filepath.Join("pkg", "detector", "testdata", "corpus", "docs")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}
	specs := []docSpec{
		{Name: "01_employment_contract", Build: doc01EmploymentContract},
		{Name: "02_pdn_consent", Build: doc02PDNConsent},
		{Name: "03_client_form", Build: doc03ClientForm},
		{Name: "04_medical_extract", Build: doc04MedicalExtract},
		{Name: "05_appeal_letter", Build: doc05AppealLetter},
		{Name: "06_power_of_attorney", Build: doc06PowerOfAttorney},
		{Name: "07_meeting_minutes", Build: doc07MeetingMinutes},
		{Name: "08_internal_memo", Build: doc08InternalMemo},
		{Name: "09_crm_export_csv", Build: doc09CRMExportCSV},
		{Name: "10_lease_agreement", Build: doc10LeaseAgreement},
	}
	for _, s := range specs {
		txt, labels := s.Build()
		txtPath := filepath.Join(outDir, s.Name+".txt")
		lblPath := filepath.Join(outDir, s.Name+".labels.json")
		if err := os.WriteFile(txtPath, []byte(txt), 0o644); err != nil {
			panic(err)
		}
		raw, err := json.MarshalIndent(labels, "", "  ")
		if err != nil {
			panic(err)
		}
		raw = append(raw, '\n')
		if err := os.WriteFile(lblPath, raw, 0o644); err != nil {
			panic(err)
		}
	}
	fmt.Printf("Generated %d fictional documents in %s\n", len(specs), outDir)
}
