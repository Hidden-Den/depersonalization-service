// Package support builds the link to the Support bot (https://bot.nuter.space/support)
// and its QR code. The app itself makes no network calls: the link only goes to the
// system browser, and the QR code is drawn locally.
//
// The link follows the triage contract (Support Triage, contrib/feedbackurl; TS twin
// src/feedback/url.ts): only four whitelisted fields — product, version, os, err — and every
// value must match its strict pattern, otherwise the field is dropped entirely, so file
// paths, e-mail addresses, spaces, user text and any other data never reach the URL.
// testdata/examples.json is shared with Support Triage: keep both copies identical.
package support

import (
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"strings"

	"rsc.io/qr"
)

// BaseURL is the public address of the Support bot.
const BaseURL = "https://bot.nuter.space/support"

// Product is this app's code in the triage product registry.
const Product = "depers"

// Products lists the product codes the bot knows (Support Triage, src/triage/products.ts).
var Products = []string{Product}

// Context is what the app may tell the bot. Empty fields are omitted.
type Context struct {
	Product string // product code from the registry, e.g. "depers"
	Version string // build version, e.g. "0.2.1", "1.4.0-rc.2"
	OS      string // OS and release, e.g. "altlinux-p10", "windows-11", "macos-15"
	Err     string // error code without text or data, e.g. "ERR_4F2A"
}

const maxField = 32

var (
	versionRe = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,3}([-+][0-9A-Za-z.]{1,24})?$`)
	osRe      = regexp.MustCompile(`^[a-z][a-z0-9]*([._-][a-z0-9]+){0,3}$`)
	errRe     = regexp.MustCompile(`^[A-Z][A-Z0-9]*(_[A-Z0-9]+){0,3}$`)
)

func clean(value string, lower bool, re *regexp.Regexp) string {
	value = strings.TrimSpace(value)
	if lower {
		value = strings.ToLower(value)
	}
	if value == "" || len(value) > maxField || !re.MatchString(value) {
		return ""
	}
	return value
}

func cleanProduct(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, known := range Products {
		if value == known {
			return value
		}
	}
	return ""
}

// URL returns the bot link with the app context. Values that fail their pattern are dropped.
func URL(ctx Context) string {
	fields := []struct{ name, value string }{
		{"product", cleanProduct(ctx.Product)},
		{"version", clean(ctx.Version, false, versionRe)},
		{"os", clean(ctx.OS, true, osRe)},
		{"err", clean(ctx.Err, false, errRe)},
	}
	var parts []string
	for _, f := range fields {
		if f.value != "" {
			parts = append(parts, f.name+"="+url.QueryEscape(f.value))
		}
	}
	if len(parts) == 0 {
		return BaseURL
	}
	return BaseURL + "?" + strings.Join(parts, "&")
}

// IsSupportURL reports whether link is a Support bot link built by URL.
func IsSupportURL(link string) bool {
	return link == BaseURL || strings.HasPrefix(link, BaseURL+"?")
}

// quietZone is the white margin around the code, in modules (the QR standard asks for 4).
const quietZone = 4

// QRSVG encodes text as a QR code and returns it as a standalone SVG: one path of black
// modules on a white background, scaled by the container.
func QRSVG(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", fmt.Errorf("encode QR code: %w", err)
	}
	side := code.Size + 2*quietZone
	var path strings.Builder
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; {
			if !code.Black(x, y) {
				x++
				continue
			}
			// Merge horizontal runs of black modules into one rectangle.
			start := x
			for x < code.Size && code.Black(x, y) {
				x++
			}
			fmt.Fprintf(&path, "M%d %dh%dv1h-%dz", start+quietZone, y+quietZone, x-start, x-start)
		}
	}
	return fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`+
			`<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="%s"/></svg>`,
		side, side, side, side, path.String()), nil
}

// OpenCommand returns the system command that opens link in the default browser on goos.
func OpenCommand(goos, link string) (string, []string) {
	switch goos {
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", link}
	case "darwin":
		return "open", []string{link}
	default: // linux (Alt Linux), *bsd
		return "xdg-open", []string{link}
	}
}

// Open hands link to the system browser and returns without waiting for it. Unlike the
// Wails runtime.BrowserOpenURL, it reports a launcher that cannot be started. Only links
// built by URL are accepted, so the app cannot be tricked into running other targets.
func Open(goos, link string) error {
	if !IsSupportURL(link) {
		return fmt.Errorf("not a Support bot link: %q", link)
	}
	name, args := OpenCommand(goos, link)
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
