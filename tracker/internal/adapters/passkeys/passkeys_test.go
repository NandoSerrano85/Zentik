package passkeys

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/NandoSerrano85/Zentik/tracker/internal/passkeytest"
)

// A statement about what kind of device it is was not asked for. One that
// comes all the same is refused before it is read, not because of what it
// says: these are long, and hold certificates somebody else wrote.
func TestAStatementAboutTheDeviceIsNotRead(t *testing.T) {
	p, err := New("https://zentik.example.com")
	if err != nil {
		t.Fatal(err)
	}
	var why string
	p.Refused = func(w string) { why = w }
	id := uuid.NewString()
	for format, want := range map[string]string{"none": "", "packed": notProven, "tpm": notRead, "apple": notRead, "fido-u2f": notRead, "android-key": notRead, "android-safetynet": notRead} {
		d := passkeytest.New(t, "https://zentik.example.com", "zentik.example.com")
		d.Format, why = format, ""
		asked, err := p.CreateOptions(make([]byte, 56), id, "Olive")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Made(d.Make(asked), id, func([]byte) error { return nil }); (err == nil) != (want == "") || why != want {
			t.Errorf("%s: %v, for %q; want %q", format, err, why, want)
		}
	}
}

// An id or a key of a size no device makes is refused in words, and not by
// the database, which would say that something went wrong on our side.
func TestAPasskeyOfAnOddSizeIsRefused(t *testing.T) {
	p, err := New("https://zentik.example.com")
	if err != nil {
		t.Fatal(err)
	}
	var why string
	p.Refused = func(w string) { why = w }
	id := uuid.NewString()
	for name, c := range map[string]struct {
		id, padding int
		want        string
	}{"usual": {32, 0, ""}, "shortest id": {16, 0, ""}, "short id": {15, 0, oddSize}, "longest id": {1023, 0, ""}, "a long key": {32, 1900, ""}, "too long a key": {32, 2100, oddSize}} {
		d := passkeytest.New(t, "https://zentik.example.com", "zentik.example.com")
		d.ID, d.Padding, why = make([]byte, c.id), c.padding, ""
		asked, err := p.CreateOptions(make([]byte, 56), id, "Olive")
		if err != nil {
			t.Fatal(err)
		}
		if k, err := p.Made(d.Make(asked), id, func([]byte) error { return nil }); (err == nil) != (c.want == "") || why != c.want {
			t.Errorf("%s: %v, for %q with a key of %d bytes; want %q", name, err, why, len(k.PublicKey), c.want)
		}
	}
}

// The address decides where every passkey works, so one that a browser would
// write differently is refused at start-up, not found out by the first
// person who cannot sign in.
func TestTheAddressIsReadStrictly(t *testing.T) {
	for address, want := range map[string]string{
		"https://zentik.example.com":      "https://zentik.example.com",
		"https://zentik.example.com/":     "https://zentik.example.com",
		"https://zentik.example.com:8443": "https://zentik.example.com:8443",
		"http://localhost:3000":           "http://localhost:3000",
		"https://localhost":               "https://localhost",
	} {
		p, err := New(address)
		if err != nil || p.Origin() != want {
			t.Errorf("%s: %v, want %s", address, err, want)
		}
	}
	for address, says := range map[string]string{
		"":                                    "web app's own address",
		"zentik.example.com":                  "web app's own address",
		"https://zentik.example.com/app":      "nothing after it",
		"https://zentik.example.com?x=1":      "nothing after it",
		"https://zentik.example.com?":         "nothing after it",
		"https://zentik.example.com/#join":    "nothing after it",
		"https://somebody@zentik.example.com": "nothing after it",
		"https://Zentik.example.com":          "lower case",
		"http://zentik.example.com":           "must be https",
		"ftp://zentik.example.com":            "must be https",
		"http://127.0.0.1:3000":               "must be a name",
		"https://10.0.0.7":                    "must be a name",
		"http://[::1]:3000":                   "must be a name",
		"https://zentik.example.com:443":      "port a browser leaves out",
		"https://zentik.example.com:":         "as a browser shows it",
		"https://zentik.example.com:0443":     "as a browser shows it",
		"https://zentik.example.com:08443":    "as a browser shows it",
		"https://zentik.example.com:0":        "as a browser shows it",
		"https://zentik.example.com:70000":    "as a browser shows it",
		"http://localhost:80":                 "port a browser leaves out",
	} {
		if _, err := New(address); err == nil || !strings.Contains(err.Error(), says) || !strings.Contains(err.Error(), "ZENTIK_PUBLIC_URL") {
			t.Errorf("%s: %v, want a refusal that names the setting and says %q", address, err, says)
		}
	}
}
