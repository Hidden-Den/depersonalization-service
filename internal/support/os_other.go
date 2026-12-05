//go:build !darwin && !windows

package support

import "os"

// OSSlug returns this machine's OS value for the bot, e.g. "altlinux-p10".
func OSSlug() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		data, _ = os.ReadFile("/usr/lib/os-release")
	}
	return LinuxSlug(string(data))
}
