package support

import "syscall"

// OSSlug returns this machine's OS value for the bot, e.g. "macos-15".
func OSSlug() string {
	v, _ := syscall.Sysctl("kern.osproductversion")
	return MacOSSlug(v)
}
