//go:build !windows

package main

// showFatalError на macOS и Linux не нужен: ошибка уходит в лог.
func showFatalError(string) {}
