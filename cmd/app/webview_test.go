package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindFixedWebview2(t *testing.T) {
	t.Run("нет папки", func(t *testing.T) {
		if got := findFixedWebview2(t.TempDir()); got != "" {
			t.Fatalf("ожидалась пустая строка, получено %q", got)
		}
	})

	t.Run("рантайм прямо в папке webview2", func(t *testing.T) {
		dir := t.TempDir()
		touch(t, filepath.Join(dir, "webview2", "msedgewebview2.exe"))
		want := filepath.Join(dir, "webview2")
		if got := findFixedWebview2(dir); got != want {
			t.Fatalf("получено %q, ожидалось %q", got, want)
		}
	})

	t.Run("рантайм во вложенной папке из .cab", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "webview2", "Microsoft.WebView2.FixedVersionRuntime.131.0.2903.70.x64")
		touch(t, filepath.Join(sub, "msedgewebview2.exe"))
		if got := findFixedWebview2(dir); got != sub {
			t.Fatalf("получено %q, ожидалось %q", got, sub)
		}
	})

	t.Run("папка программы неизвестна — рабочий каталог не используется", func(t *testing.T) {
		dir := t.TempDir()
		touch(t, filepath.Join(dir, "webview2", "msedgewebview2.exe"))
		t.Chdir(dir)
		if got := findFixedWebview2(""); got != "" {
			t.Fatalf("ожидалась пустая строка, получено %q", got)
		}
	})

	t.Run("папка без msedgewebview2.exe", func(t *testing.T) {
		dir := t.TempDir()
		touch(t, filepath.Join(dir, "webview2", "readme.txt"))
		if got := findFixedWebview2(dir); got != "" {
			t.Fatalf("ожидалась пустая строка, получено %q", got)
		}
	})
}

func TestWindowsOptionsMessagesInRussian(t *testing.T) {
	opts := windowsOptions(t.TempDir())
	if opts.WebviewBrowserPath != "" {
		t.Fatalf("без папки webview2 путь должен быть пустым, получено %q", opts.WebviewBrowserPath)
	}
	if opts.Messages == nil {
		t.Fatal("тексты ошибок WebView2 не заданы")
	}
	m := opts.Messages
	if m.Webview2NotInstalled != "Не найден WebView2 Runtime" {
		t.Errorf("Webview2NotInstalled = %q", m.Webview2NotInstalled)
	}
	if m.Error != "Ошибка" {
		t.Errorf("Error = %q", m.Error)
	}
	for name, text := range map[string]string{
		"ContactAdmin":         m.ContactAdmin,
		"InvalidFixedWebview2": m.InvalidFixedWebview2,
		"WebView2ProcessCrash": m.WebView2ProcessCrash,
	} {
		if !strings.Contains(text, "WebView2") || !strings.ContainsAny(text, "абвгдеёжзийклмнопрстуфхцчшщъыьэюя") {
			t.Errorf("%s не на русском: %q", name, text)
		}
	}
}
