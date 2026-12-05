//go:build windows

package main

import "golang.org/x/sys/windows"

// showFatalError показывает окно с ошибкой запуска. Программа собирается
// с -H windowsgui, у неё нет консоли, поэтому без окна пользователь
// не увидел бы причину.
func showFatalError(msg string) {
	text, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return
	}
	title, _ := windows.UTF16PtrFromString("Деперсонализация ПД")
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
}
