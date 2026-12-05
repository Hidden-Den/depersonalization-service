package desktop

import (
	"net/url"
	"testing"

	"dep_service/internal/support"
	"dep_service/internal/version"
)

func TestGetSupportLink(t *testing.T) {
	got, err := (&DesktopApp{}).GetSupportLink()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(got.URL)
	if err != nil || !support.IsSupportURL(got.URL) {
		t.Fatalf("bad link %q: %v", got.URL, err)
	}
	q := u.Query()
	// Exactly the three fields the app sends: anything else would be a leak.
	if len(q) != 3 || q.Get("product") != support.Product || q.Get("version") != version.Version || q.Get("os") == "" {
		t.Errorf("unexpected query %v", q)
	}
	// The QR code must encode exactly the returned link (QRSVG itself is checked
	// module by module in internal/support).
	want, err := support.QRSVG(got.URL)
	if err != nil || got.QRSVG != want {
		t.Errorf("QR code does not encode %s", got.URL)
	}
}
