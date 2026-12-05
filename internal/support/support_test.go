package support

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"rsc.io/qr"
)

type example struct {
	Name  string            `json:"name"`
	Input map[string]string `json:"input"`
	Want  string            `json:"want"`
}

// testdata/examples.json is shared with Support Triage (contrib/feedbackurl).
func TestSharedExamples(t *testing.T) {
	data, err := os.ReadFile("testdata/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []example
	if err := json.Unmarshal(data, &examples); err != nil {
		t.Fatal(err)
	}
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			got := URL(Context{Product: ex.Input["product"], Version: ex.Input["version"], OS: ex.Input["os"], Err: ex.Input["err"]})
			if got != ex.Want {
				t.Errorf("got %s, want %s", got, ex.Want)
			}
		})
	}
}

func TestHostileValuesNeverLeak(t *testing.T) {
	hostile := []string{
		"/home/ivanov/Документы/клиенты.xlsx", `C:\Users\Ivanov\a.xlsx`, "ivanov@corp.ru", "Иванов Иван",
		"123-456-789 01", "0.2.1 /etc/passwd", "ERR_1&email=x@y.ru", "../../secret", "%2Fhome", "v1?x=1#frag",
	}
	for _, v := range hostile {
		if got := URL(Context{Product: v, Version: v, OS: v, Err: v}); got != BaseURL {
			t.Errorf("%q leaked: %s", v, got)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	u, err := url.Parse(URL(Context{Product: "DEPERS", Version: "2026.12.1+build5", OS: "Windows-11", Err: "ERR_4F2A"}))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("product") != "depers" || q.Get("version") != "2026.12.1+build5" || q.Get("os") != "windows-11" || q.Get("err") != "ERR_4F2A" || len(q) != 4 {
		t.Errorf("unexpected query %v", q)
	}
}

func TestIsSupportURL(t *testing.T) {
	for _, link := range []string{BaseURL, URL(Context{Product: Product, Version: "1.19.0"})} {
		if !IsSupportURL(link) {
			t.Errorf("%s rejected", link)
		}
	}
	for _, link := range []string{"https://evil.example/support", "file:///etc/passwd", BaseURL + ".evil.example", BaseURL + "/../x", "calc.exe", ""} {
		if IsSupportURL(link) {
			t.Errorf("%s accepted", link)
		}
	}
}

func TestQRSVG(t *testing.T) {
	svg, err := QRSVG(URL(Context{Product: Product, Version: "1.19.0", OS: "altlinux-p10"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 `) || !strings.HasSuffix(svg, `"/></svg>`) {
		t.Fatalf("unexpected SVG: %.120s", svg)
	}
	// Decode the path back into modules and compare with the encoder's matrix.
	text := URL(Context{Product: Product, Version: "1.19.0", OS: "altlinux-p10"})
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		t.Fatal(err)
	}
	side := code.Size + 2*quietZone
	if !strings.Contains(svg, fmt.Sprintf(`viewBox="0 0 %d %d"`, side, side)) {
		t.Errorf("viewBox does not match %d modules plus quiet zone", code.Size)
	}
	d := svg[strings.Index(svg, ` d="`)+4 : strings.LastIndex(svg, `"/>`)]
	black := make(map[[2]int]bool)
	for _, run := range strings.Split(strings.TrimSuffix(d, "z"), "z") {
		var x, y, w, w2 int
		if _, err := fmt.Sscanf(run, "M%d %dh%dv1h-%d", &x, &y, &w, &w2); err != nil || w != w2 || w <= 0 {
			t.Fatalf("bad run %q: %v", run, err)
		}
		for i := 0; i < w; i++ {
			if black[[2]int{x + i, y}] {
				t.Fatalf("module %d,%d drawn twice", x+i, y)
			}
			black[[2]int{x + i, y}] = true
		}
	}
	for y := -quietZone; y < code.Size+quietZone; y++ {
		for x := -quietZone; x < code.Size+quietZone; x++ {
			inside := x >= 0 && y >= 0 && x < code.Size && y < code.Size
			if want := inside && code.Black(x, y); black[[2]int{x + quietZone, y + quietZone}] != want {
				t.Fatalf("module %d,%d: drawn %v, want %v", x, y, !want, want)
			}
		}
	}
	if strings.Count(svg, "<") != 4 { // <svg>, <rect>, <path>, </svg>
		t.Errorf("SVG must hold only svg, rect and path elements")
	}
}

func TestMacOSSlug(t *testing.T) {
	cases := map[string]string{"15.3.1": "macos-15", "26.0": "macos-26", "": "macos", "x": "macos"}
	for in, want := range cases {
		if got := MacOSSlug(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func TestWindowsSlug(t *testing.T) {
	cases := []struct {
		major, build uint32
		want         string
	}{
		{10, 26100, "windows-11"}, {10, 22000, "windows-11"}, {10, 19045, "windows-10"},
		{6, 9600, "windows-older"}, {0, 0, "windows"},
	}
	for _, c := range cases {
		if got := WindowsSlug(c.major, c.build); got != c.want {
			t.Errorf("%d.%d: got %s, want %s", c.major, c.build, got, c.want)
		}
	}
}

func TestLinuxSlug(t *testing.T) {
	cases := map[string]string{
		"NAME=\"ALT Workstation\"\nID=altlinux\nVERSION_ID=10.2\n": "altlinux-p10",
		"ID=altlinux\nVERSION_ID=p11\n":                            "altlinux-p11",
		"ID=altlinux\n":                                            "altlinux",
		"ID=ubuntu\nVERSION_ID=\"24.04\"\n":                        "ubuntu",
		"":                                                         "linux",
	}
	for in, want := range cases {
		if got := LinuxSlug(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func TestOSSlugPassesURLPattern(t *testing.T) {
	got := URL(Context{OS: OSSlug()})
	if !strings.Contains(got, "?os=") {
		t.Errorf("OSSlug %q dropped by the URL pattern", OSSlug())
	}
}

func TestOpenCommand(t *testing.T) {
	link := URL(Context{Product: Product})
	cases := map[string][]string{
		"windows": {"rundll32", "url.dll,FileProtocolHandler", link},
		"darwin":  {"open", link},
		"linux":   {"xdg-open", link},
	}
	for goos, want := range cases {
		name, args := OpenCommand(goos, link)
		if got := append([]string{name}, args...); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", goos, got, want)
		}
	}
}

func TestOpenRejectsForeignLinks(t *testing.T) {
	for _, link := range []string{"https://evil.example/support", "file:///etc/passwd", BaseURL + ".evil.example", "calc.exe"} {
		if err := Open("linux", link); err == nil {
			t.Errorf("%s accepted", link)
		}
	}
}
