package perftest

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"html"
	"os"
	"strconv"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

// The synthetic table mirrors the shape of a real HR training report: 30
// columns, one FIO column, an employee ID, a work email, several dates and a
// handful of low-cardinality categorical columns.
var perfHeaders = []string{
	"Наименование организации", "Группирующий узел", "МРФ/РФ", "Блок кода функции",
	"Код функции", "Полный путь", "ФИО", "Табельный номер", "Текущая должность",
	"Группа назначения", "Статус назначения", "Состояние сотрудника",
	"Рабочая почта сотрудника", "Дата приема", "Дата увольнения", "Уволен",
	"Категория сотрудника", "Актуальное название курса", "Статус курса",
	"Направление обучения", "Дата назначения курса", "Дата начала изучения курса",
	"Дата завершения курса", "Баллы", "Перезачет курса", "Тип назначения",
	"Готовность рекомендовать курс", "Маркер ШЕ", "Канал продаж B2C", "Комментарий",
}

var (
	perfLast   = []string{"Иванов", "Петров", "Сидоров", "Кузнецов", "Смирнов", "Попов", "Васильев", "Соколов", "Михайлов", "Новиков", "Фёдоров", "Морозов", "Волков", "Алексеев", "Лебедев", "Семёнов", "Егоров", "Павлов", "Козлов", "Степанов"}
	perfFirst  = []string{"Иван", "Пётр", "Сергей", "Андрей", "Алексей", "Дмитрий", "Михаил", "Николай", "Олег", "Павел", "Роман", "Юрий"}
	perfPatr   = []string{"Иванович", "Петрович", "Сергеевич", "Андреевич", "Алексеевич", "Дмитриевич", "Михайлович", "Николаевич", "Олегович", "Павлович"}
	perfLatin  = []string{"ivanov", "petrov", "sidorov", "kuznetsov", "smirnov", "popov", "vasiliev", "sokolov", "mikhailov", "novikov", "fedorov", "morozov", "volkov", "alekseev", "lebedev", "semenov", "egorov", "pavlov", "kozlov", "stepanov"}
	perfOrgs   = []string{`ПАО "Ростелеком"`, `АО "РТ Лабс"`, `ООО "Башинформсвязь"`}
	perfNodes  = []string{"Макрорегиональный филиал Центр", "Макрорегиональный филиал Волга", "Макрорегиональный филиал Юг", "Корпоративный центр"}
	perfPos    = []string{"Инженер", "Ведущий инженер", "Специалист", "Менеджер по продажам", "Руководитель группы", "Монтажник связи"}
	perfCourse = []string{"Информационная безопасность", "Охрана труда", "Работа с клиентами", "Продукты B2C", "Основы цифровой экономики", "Этика делового общения", "Пожарная безопасность"}
	perfStatus = []string{"Назначен", "В процессе", "Завершён", "Просрочен"}
	perfNotes  = []string{"", "", "", "Перенос сроков по заявлению", "Повторное прохождение", "Звонил +7 916 123-45-67, просил продлить", "Согласовано с Ивановым И.И."}
)

// perfRow builds data row r (0-based) deterministically.
func perfRow(r int) []string {
	li, fi, pi := r%len(perfLast), (r/7)%len(perfFirst), (r/13)%len(perfPatr)
	day := 1 + r%28
	month := 1 + (r/28)%12
	date := func(shift int) string {
		return fmt.Sprintf("%02d.%02d.2025", 1+(day+shift)%28, month)
	}
	fired := ""
	firedFlag := "Нет"
	if r%17 == 0 {
		fired = date(5)
		firedFlag = "Да"
	}
	return []string{
		perfOrgs[r%len(perfOrgs)],
		perfNodes[r%len(perfNodes)],
		"РФ",
		"F" + strconv.Itoa(100+r%40),
		strconv.Itoa(1000 + r%250),
		perfNodes[r%len(perfNodes)] + " / Отдел " + strconv.Itoa(r%60),
		perfLast[li] + " " + perfFirst[fi] + " " + perfPatr[pi],
		strconv.Itoa(100000 + r%90000),
		perfPos[r%len(perfPos)],
		"Группа " + strconv.Itoa(r%12),
		perfStatus[r%len(perfStatus)],
		"Работает",
		fmt.Sprintf("%s.%d@rt.example.ru", perfLatin[li], r%90000),
		date(0),
		fired,
		firedFlag,
		"Специалисты",
		perfCourse[r%len(perfCourse)],
		perfStatus[(r/3)%len(perfStatus)],
		"Обязательное",
		date(1),
		date(2),
		date(9),
		strconv.Itoa(r % 101),
		"Нет",
		"Автоматическое",
		strconv.Itoa(r % 11),
		"",
		"Нет",
		perfComment(r, li, fi),
	}
}

// perfComment mixes repeated and unique comments, as in real exports: about half
// of the cells are empty or stock phrases, the rest carry row-specific PII.
func perfComment(r, li, fi int) string {
	switch r % 6 {
	case 0, 1:
		return perfNotes[r%len(perfNotes)]
	case 2:
		return fmt.Sprintf("Звонил +7 916 %03d-%02d-%02d, просил продлить до %02d.%02d", r%1000, r%100, (r/100)%100, 1+r%28, 1+r%12)
	case 3:
		return fmt.Sprintf("Согласовано с %s %s, заявка №%d", perfLast[(li+3)%len(perfLast)], perfFirst[fi], 10000+r)
	case 4:
		return fmt.Sprintf("Перенос сроков по заявлению от %02d.%02d.2025, руководитель %s", 1+r%28, 1+r%12, perfLast[(li+5)%len(perfLast)])
	default:
		return ""
	}
}

func writeCSV(path string, rows int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	bw := bufio.NewWriterSize(f, 1<<20)
	w := csv.NewWriter(bw)
	if err := w.Write(perfHeaders); err != nil {
		return err
	}
	for r := 0; r < rows; r++ {
		if err := w.Write(perfRow(r)); err != nil {
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}
	return bw.Flush()
}

func writeXLSX(path string, sheets, rows int) error {
	xl := excelize.NewFile()
	defer xl.Close()
	for s := 0; s < sheets; s++ {
		name := fmt.Sprintf("кв%d", s+1)
		if s == 0 {
			if err := xl.SetSheetName("Sheet1", name); err != nil {
				return err
			}
		} else if _, err := xl.NewSheet(name); err != nil {
			return err
		}
		sw, err := xl.NewStreamWriter(name)
		if err != nil {
			return err
		}
		toAny := func(vals []string) []interface{} {
			out := make([]interface{}, len(vals))
			for i, v := range vals {
				out[i] = v
			}
			return out
		}
		if err := sw.SetRow("A1", toAny(perfHeaders)); err != nil {
			return err
		}
		for r := 0; r < rows; r++ {
			cell, _ := excelize.CoordinatesToCellName(1, r+2)
			if err := sw.SetRow(cell, toAny(perfRow(r))); err != nil {
				return err
			}
		}
		if err := sw.Flush(); err != nil {
			return err
		}
	}
	return xl.SaveAs(path)
}

func writeODS(path string, sheets, rows int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	mw, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		return err
	}
	if _, err := mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet")); err != nil {
		return err
	}
	cw, err := zw.Create("content.xml")
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(cw, 1<<20)
	bw.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"` +
		` xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"` +
		` xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">` +
		`<office:body><office:spreadsheet>`)
	writeRow := func(vals []string) {
		bw.WriteString("<table:table-row>")
		for _, v := range vals {
			if v == "" {
				bw.WriteString("<table:table-cell/>")
				continue
			}
			bw.WriteString(`<table:table-cell office:value-type="string"><text:p>`)
			bw.WriteString(html.EscapeString(v))
			bw.WriteString("</text:p></table:table-cell>")
		}
		bw.WriteString("</table:table-row>")
	}
	for s := 0; s < sheets; s++ {
		fmt.Fprintf(bw, `<table:table table:name="кв%d">`, s+1)
		writeRow(perfHeaders)
		for r := 0; r < rows; r++ {
			writeRow(perfRow(r))
		}
		bw.WriteString("</table:table>")
	}
	bw.WriteString("</office:spreadsheet></office:body></office:document-content>")
	if err := bw.Flush(); err != nil {
		return err
	}
	return zw.Close()
}

// --- XLSB (BIFF12) ---

func b12ID(buf *bytes.Buffer, id int) {
	// Record IDs are stored as their own little-endian bytes (0x019C -> 9C 01).
	for {
		b := byte(id & 0xFF)
		id >>= 8
		if id == 0 {
			buf.WriteByte(b)
			return
		}
		buf.WriteByte(b)
	}
}

func b12Len(buf *bytes.Buffer, n int) {
	for {
		b := byte(n & 0x7F)
		n >>= 7
		if n > 0 {
			buf.WriteByte(b | 0x80)
			continue
		}
		buf.WriteByte(b)
		return
	}
}

func b12Rec(buf *bytes.Buffer, id int, payload []byte) {
	b12ID(buf, id)
	b12Len(buf, len(payload))
	buf.Write(payload)
}

func b12Str(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 4+2*len(u))
	binary.LittleEndian.PutUint32(out, uint32(len(u)))
	for i, c := range u {
		binary.LittleEndian.PutUint16(out[4+2*i:], c)
	}
	return out
}

func le32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func writeXLSB(path string, sheets, rows int) error {
	var strs []string
	idx := map[string]uint32{}
	add := func(s string) uint32 {
		if i, ok := idx[s]; ok {
			return i
		}
		i := uint32(len(strs))
		idx[s] = i
		strs = append(strs, s)
		return i
	}
	for _, h := range perfHeaders {
		add(h)
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)

	var rels bytes.Buffer
	rels.WriteString(`<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	var wb bytes.Buffer
	b12Rec(&wb, 0x0183, nil)
	b12Rec(&wb, 0x018F, nil)
	for s := 0; s < sheets; s++ {
		var rec bytes.Buffer
		rec.Write(le32(0))
		rec.Write(le32(uint32(s + 1)))
		rec.Write(b12Str(fmt.Sprintf("rId%d", s+1)))
		rec.Write(b12Str(fmt.Sprintf("кв%d", s+1)))
		b12Rec(&wb, 0x019C, rec.Bytes())
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.bin"/>`, s+1, s+1)
	}
	b12Rec(&wb, 0x0190, nil)
	b12Rec(&wb, 0x0184, nil)
	fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.bin"/>`, sheets+1)
	rels.WriteString(`</Relationships>`)

	for s := 0; s < sheets; s++ {
		w, err := zw.Create(fmt.Sprintf("xl/worksheets/sheet%d.bin", s+1))
		if err != nil {
			return err
		}
		bw := bufio.NewWriterSize(w, 1<<20)
		var ws bytes.Buffer
		flush := func() error {
			_, err := bw.Write(ws.Bytes())
			ws.Reset()
			return err
		}
		b12Rec(&ws, 0x0181, nil)
		var dim bytes.Buffer
		dim.Write(le32(0))
		dim.Write(le32(uint32(rows)))
		dim.Write(le32(0))
		dim.Write(le32(uint32(len(perfHeaders) - 1)))
		b12Rec(&ws, 0x0194, dim.Bytes())
		b12Rec(&ws, 0x0191, nil)
		cell := make([]byte, 12)
		writeVals := func(r int, vals []string) {
			b12Rec(&ws, 0x0000, le32(uint32(r)))
			for c, v := range vals {
				if v == "" {
					continue
				}
				binary.LittleEndian.PutUint32(cell[0:], uint32(c))
				binary.LittleEndian.PutUint32(cell[4:], 0)
				binary.LittleEndian.PutUint32(cell[8:], add(v))
				b12Rec(&ws, 0x0007, cell)
			}
		}
		writeVals(0, perfHeaders)
		for r := 0; r < rows; r++ {
			writeVals(r+1, perfRow(r))
			if ws.Len() > 1<<20 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		b12Rec(&ws, 0x0192, nil)
		b12Rec(&ws, 0x0182, nil)
		if err := flush(); err != nil {
			return err
		}
		if err := bw.Flush(); err != nil {
			return err
		}
	}

	var sst bytes.Buffer
	b12Rec(&sst, 0x019F, append(le32(uint32(len(strs))), le32(uint32(len(strs)))...))
	for _, s := range strs {
		b12Rec(&sst, 0x0013, append([]byte{0}, b12Str(s)...))
	}
	b12Rec(&sst, 0x01A0, nil)

	for name, data := range map[string][]byte{
		"xl/_rels/workbook.bin.rels": rels.Bytes(),
		"xl/workbook.bin":            wb.Bytes(),
		"xl/sharedStrings.bin":       sst.Bytes(),
	} {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	return zw.Close()
}

// --- XLS (BIFF8 in a compound file) ---

func biffRec(buf *bytes.Buffer, id uint16, payload []byte) {
	var h [4]byte
	binary.LittleEndian.PutUint16(h[0:], id)
	binary.LittleEndian.PutUint16(h[2:], uint16(len(payload)))
	buf.Write(h[:])
	buf.Write(payload)
}

// biffUnicode encodes s as an uncompressed BIFF8 string body: flag byte + UTF-16LE.
func biffUnicode(s string) (chars int, body []byte) {
	u := utf16.Encode([]rune(s))
	body = make([]byte, 1+2*len(u))
	body[0] = 0x01
	for i, c := range u {
		binary.LittleEndian.PutUint16(body[1+2*i:], c)
	}
	return len(u), body
}

func xlsSheetStream(rows int) []byte {
	var ws bytes.Buffer
	biffRec(&ws, 0x0809, []byte{0x00, 0x06, 0x10, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	writeVals := func(r int, vals []string) {
		var ri [16]byte
		binary.LittleEndian.PutUint16(ri[0:], uint16(r))
		binary.LittleEndian.PutUint16(ri[4:], uint16(len(vals)))
		biffRec(&ws, 0x0208, ri[:])
		for c, v := range vals {
			if v == "" {
				continue
			}
			n, body := biffUnicode(v)
			p := make([]byte, 8, 8+len(body))
			binary.LittleEndian.PutUint16(p[0:], uint16(r))
			binary.LittleEndian.PutUint16(p[2:], uint16(c))
			binary.LittleEndian.PutUint16(p[6:], uint16(n))
			biffRec(&ws, 0x0204, append(p, body...))
		}
	}
	writeVals(0, perfHeaders)
	for r := 0; r < rows; r++ {
		writeVals(r+1, perfRow(r))
	}
	biffRec(&ws, 0x000A, nil)
	return ws.Bytes()
}

func writeXLS(path string, sheets, rows int) error {
	if rows > 65535 {
		rows = 65535
	}
	sheetData := xlsSheetStream(rows)

	build := func(offsets []uint32) []byte {
		var g bytes.Buffer
		biffRec(&g, 0x0809, []byte{0x00, 0x06, 0x05, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
		biffRec(&g, 0x0042, []byte{0xB0, 0x04})
		for s := 0; s < sheets; s++ {
			n, body := biffUnicode(fmt.Sprintf("кв%d", s+1))
			p := make([]byte, 7, 7+len(body))
			if offsets != nil {
				binary.LittleEndian.PutUint32(p[0:], offsets[s])
			}
			p[6] = byte(n)
			biffRec(&g, 0x0085, append(p, body...))
		}
		biffRec(&g, 0x000A, nil)
		return g.Bytes()
	}
	globals := build(nil)
	offsets := make([]uint32, sheets)
	for s := range offsets {
		offsets[s] = uint32(len(globals) + s*len(sheetData))
	}
	var stream bytes.Buffer
	stream.Write(build(offsets))
	for s := 0; s < sheets; s++ {
		stream.Write(sheetData)
	}
	return os.WriteFile(path, cfbWrap("Workbook", stream.Bytes()), 0o644)
}

// cfbWrap packs one stream into a version-3 compound file (512-byte sectors),
// using DIFAT sectors when the FAT outgrows the 109 header slots.
func cfbWrap(name string, data []byte) []byte {
	const (
		sec       = 512
		endChain  = 0xFFFFFFFE
		free      = 0xFFFFFFFF
		fatSect   = 0xFFFFFFFD
		difatSect = 0xFFFFFFFC
	)
	if len(data) < 4096 {
		data = append(data, make([]byte, 4096-len(data))...)
	}
	nData := (len(data) + sec - 1) / sec
	nFat, nDifat := 1, 0
	for {
		if nFat > 109 {
			nDifat = (nFat - 109 + 126) / 127
		}
		if nFat*128 >= nData+1+nFat+nDifat {
			break
		}
		nFat++
	}
	dirSec := nData
	fatStart := dirSec + 1
	difatStart := fatStart + nFat
	total := difatStart + nDifat

	fat := make([]uint32, nFat*128)
	for i := range fat {
		fat[i] = free
	}
	for i := 0; i < nData; i++ {
		fat[i] = uint32(i + 1)
	}
	fat[nData-1] = endChain
	fat[dirSec] = endChain
	for i := 0; i < nFat; i++ {
		fat[fatStart+i] = fatSect
	}
	for i := 0; i < nDifat; i++ {
		fat[difatStart+i] = difatSect
	}

	out := make([]byte, sec*(1+total))
	h := out[:sec]
	binary.LittleEndian.PutUint32(h[0:], 0xE011CFD0)
	binary.LittleEndian.PutUint32(h[4:], 0xE11AB1A1)
	binary.LittleEndian.PutUint16(h[24:], 0x3E)
	binary.LittleEndian.PutUint16(h[26:], 3)
	binary.LittleEndian.PutUint16(h[28:], 0xFFFE)
	binary.LittleEndian.PutUint16(h[30:], 9)
	binary.LittleEndian.PutUint16(h[32:], 6)
	binary.LittleEndian.PutUint32(h[44:], uint32(nFat))
	binary.LittleEndian.PutUint32(h[48:], uint32(dirSec))
	binary.LittleEndian.PutUint32(h[56:], 4096)
	binary.LittleEndian.PutUint32(h[60:], endChain)
	binary.LittleEndian.PutUint32(h[64:], 0)
	if nDifat > 0 {
		binary.LittleEndian.PutUint32(h[68:], uint32(difatStart))
	} else {
		binary.LittleEndian.PutUint32(h[68:], endChain)
	}
	binary.LittleEndian.PutUint32(h[72:], uint32(nDifat))
	for i := 0; i < 109; i++ {
		v := uint32(free)
		if i < nFat {
			v = uint32(fatStart + i)
		}
		binary.LittleEndian.PutUint32(h[76+4*i:], v)
	}

	secAt := func(i int) []byte { return out[sec*(1+i) : sec*(2+i)] }
	for i := 0; i < nData; i++ {
		end := (i + 1) * sec
		if end > len(data) {
			end = len(data)
		}
		copy(secAt(i), data[i*sec:end])
	}

	dir := secAt(dirSec)
	entry := func(off int, n string, typ byte, child, start, size uint32) {
		e := dir[off : off+128]
		u := utf16.Encode([]rune(n))
		for i, c := range u {
			binary.LittleEndian.PutUint16(e[2*i:], c)
		}
		binary.LittleEndian.PutUint16(e[64:], uint16(2*(len(u)+1)))
		e[66] = typ
		e[67] = 1
		binary.LittleEndian.PutUint32(e[68:], free)
		binary.LittleEndian.PutUint32(e[72:], free)
		binary.LittleEndian.PutUint32(e[76:], child)
		binary.LittleEndian.PutUint32(e[116:], start)
		binary.LittleEndian.PutUint32(e[120:], size)
	}
	entry(0, "Root Entry", 5, 1, endChain, 0)
	entry(128, name, 2, free, 0, uint32(len(data)))
	for off := 256; off < sec; off += 128 {
		binary.LittleEndian.PutUint32(dir[off+68:], free)
		binary.LittleEndian.PutUint32(dir[off+72:], free)
		binary.LittleEndian.PutUint32(dir[off+76:], free)
	}

	for i := 0; i < nFat; i++ {
		s := secAt(fatStart + i)
		for j := 0; j < 128; j++ {
			binary.LittleEndian.PutUint32(s[4*j:], fat[i*128+j])
		}
	}
	for d := 0; d < nDifat; d++ {
		s := secAt(difatStart + d)
		for j := 0; j < 127; j++ {
			k := 109 + d*127 + j
			v := uint32(free)
			if k < nFat {
				v = uint32(fatStart + k)
			}
			binary.LittleEndian.PutUint32(s[4*j:], v)
		}
		next := uint32(endChain)
		if d+1 < nDifat {
			next = uint32(difatStart + d + 1)
		}
		binary.LittleEndian.PutUint32(s[508:], next)
	}
	return out
}
