package support

import "golang.org/x/sys/windows"

// OSSlug returns this machine's OS value for the bot, e.g. "windows-11".
func OSSlug() string {
	v := windows.RtlGetVersion()
	if v == nil {
		return "windows"
	}
	return WindowsSlug(v.MajorVersion, v.BuildNumber)
}
