package desktop

import (
	goruntime "runtime"

	"dep_service/internal/support"
	"dep_service/internal/version"
)

// SupportLink is what the support window shows: the bot link and its QR code as SVG.
type SupportLink struct {
	URL   string `json:"url"`
	QRSVG string `json:"qrSvg"`
}

// supportURL builds the Support bot link with the product, version and OS, so the bot
// does not ask for them. Nothing else leaves the app: support.URL drops any other data.
func supportURL() string {
	return support.URL(support.Context{
		Product: support.Product,
		Version: version.Version,
		OS:      support.OSSlug(),
	})
}

// GetSupportLink returns the Support bot link and its QR code, drawn locally.
func (a *DesktopApp) GetSupportLink() (SupportLink, error) {
	link := supportURL()
	svg, err := support.QRSVG(link)
	if err != nil {
		return SupportLink{}, err
	}
	return SupportLink{URL: link, QRSVG: svg}, nil
}

// OpenSupportLink opens the Support bot in the system browser. The link is built here,
// not taken from the frontend, so the window cannot be made to open anything else.
// A browser launcher that fails to start is returned as an error for the frontend toast.
func (a *DesktopApp) OpenSupportLink() error {
	return support.Open(goruntime.GOOS, supportURL())
}
