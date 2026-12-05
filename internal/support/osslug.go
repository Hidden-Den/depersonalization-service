package support

import (
	"strconv"
	"strings"
)

// The bot's OS values: "macos[-N]", "windows-11" / "windows-10" / "windows-older",
// "altlinux-pN" / "altlinux", or any other lowercase slug. The pattern in URL is the last guard.

// MacOSSlug turns the macOS product version ("15.3.1") into "macos-15".
func MacOSSlug(productVersion string) string {
	major, _, _ := strings.Cut(strings.TrimSpace(productVersion), ".")
	if n, err := strconv.Atoi(major); err == nil && n > 0 {
		return "macos-" + strconv.Itoa(n)
	}
	return "macos"
}

// WindowsSlug turns the kernel version into the bot's Windows value.
// Windows 11 still reports major version 10 and differs only by build ≥ 22000.
func WindowsSlug(major, build uint32) string {
	switch {
	case major == 0:
		return "windows"
	case major < 10:
		return "windows-older"
	case major == 10 && build >= 22000:
		return "windows-11"
	case major == 10:
		return "windows-10"
	default:
		return "windows"
	}
}

// LinuxSlug reads /etc/os-release content: Alt "10.2" becomes "altlinux-p10",
// other distributions give their ID ("ubuntu"), unknown gives "linux".
func LinuxSlug(osRelease string) string {
	fields := map[string]string{}
	for _, line := range strings.Split(osRelease, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			fields[key] = strings.Trim(value, `"'`)
		}
	}
	id := strings.ToLower(fields["ID"])
	if id == "" {
		return "linux"
	}
	if id != "altlinux" {
		return id
	}
	major, _, _ := strings.Cut(strings.TrimPrefix(strings.ToLower(fields["VERSION_ID"]), "p"), ".")
	if n, err := strconv.Atoi(major); err == nil && n > 0 {
		return "altlinux-p" + strconv.Itoa(n)
	}
	return "altlinux"
}
