package detector

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unsafe"
)

// Persons beyond the old 20 000 cap used to be added again and again.
func TestPersonIndexDeduplicatesLargeSheets(t *testing.T) {
	idx := NewPersonIndex()
	const people = 25000
	name := func(i int) string {
		return fmt.Sprintf("Тестов%c%c%c Иван Петрович", 'а'+rune(i%30), 'а'+rune(i/30%30), 'а'+rune(i/900))
	}
	for range 2 {
		for i := range people {
			idx.AddColumnValue(EntityFIO, name(i))
		}
	}
	if idx.Len() != people {
		t.Errorf("Len() = %d, want %d", idx.Len(), people)
	}
}

func TestFindTextMatchesInContextCache(t *testing.T) {
	idx := NewPersonIndex()
	const text = "Передать Бондарчуку документы"
	if got := FindTextMatchesInContext(text, nil, idx); len(got) != 0 {
		t.Fatalf("unexpected %v", got)
	}
	idx.AddColumnValue(EntityFIO, "Бондарчук Сергей Петрович")
	first := FindTextMatchesInContext(text, nil, idx)
	if len(first) != 1 {
		t.Fatalf("a new person must invalidate the cache: %v", first)
	}
	first[0].Value = "spoiled"
	again := FindTextMatchesInContext(text, nil, idx)
	if len(again) != 1 || again[0].Value == "spoiled" {
		t.Errorf("caller changed the cache: %v", again)
	}
	if got := FindTextMatchesInContext(text, map[string]bool{"FIO": true}, idx); len(got) != 0 {
		t.Errorf("disabled types must bypass the cache: %v", got)
	}
}

// The cache must not keep alive the buffer that a text was cut from.
func TestMatchCacheCopiesText(t *testing.T) {
	buf := strings.Repeat("x", 1<<20) + "Иванов, тел."
	text := buf[1<<20:]
	var c matchCache
	c.put(text, []TextMatch{{Start: 0, End: 12, Value: text[:12]}, {Start: 0, End: 2, Value: buf[:5]}})
	got, ok := c.get(text)
	if !ok || got[0].Value != "Иванов" || got[1].Value != "xxxxx" {
		t.Fatalf("got %v, %v", got, ok)
	}
	inside := func(s string) bool {
		p, b := uintptr(unsafe.Pointer(unsafe.StringData(s))), uintptr(unsafe.Pointer(unsafe.StringData(buf)))
		return p >= b && p < b+uintptr(len(buf))
	}
	for key, v := range c.m {
		if inside(key) || inside(v[0].Value) || inside(v[1].Value) {
			t.Error("cache points into the source buffer")
		}
	}
}

func TestPersonIndexSeenColumnsStartOver(t *testing.T) {
	idx := NewPersonIndex()
	for i := range maxSeenColumnValues + 10 {
		idx.AddColumnValue(EntityPhone, strconv.Itoa(i))
	}
	if n := len(idx.seenCols); n != 10 {
		t.Errorf("len(seenCols) = %d, want 10", n)
	}
}

// A full cache keeps the generation filled last, so a batch analyzed just before
// the rotation is still served.
func TestMatchCacheRotatesGenerations(t *testing.T) {
	var c matchCache
	big := strings.Repeat("я", matchCacheMaxText/4) // 2 bytes a rune: under matchCacheMaxText
	n := 0
	put := func() string {
		n++
		s := big + strconv.Itoa(n)
		c.put(s, nil)
		return s
	}
	first := put()
	for c.prev == nil {
		put()
	}
	if _, ok := c.get(first); !ok {
		t.Fatal("the previous generation must still be readable after one rotation")
	}
	recent := put()
	for {
		if _, ok := c.m[recent]; !ok {
			break // rotated into the previous generation
		}
		put()
	}
	if _, ok := c.get(recent); !ok {
		t.Fatal("a value put just before a rotation must still be readable")
	}
	if _, ok := c.get(first); ok {
		t.Fatal("two rotations must drop the oldest generation")
	}
}
