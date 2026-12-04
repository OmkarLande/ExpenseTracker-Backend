package domain_auth

import (
	"io"
	"mime/quotedprintable"
	"strings"
	"testing"
)

func TestHTMLMessageIsSevenBitAndRoundTrips(t *testing.T) {
	html := "<p>🍔 Contro · 💸 Salary · ₹1,200.00 – ok</p>"
	msg := string(htmlMessage("Your Finny report 🍔", html))

	for i := 0; i < len(msg); i++ {
		if msg[i] >= 0x80 {
			t.Fatalf("byte %#x at %d: relays without 8BITMIME would mangle this", msg[i], i)
		}
	}
	head, body, ok := strings.Cut(msg, "\r\n\r\n")
	if !ok || !strings.Contains(head, "Content-Transfer-Encoding: quoted-printable") || !strings.Contains(head, "Subject: =?UTF-8?q?") {
		t.Fatalf("headers: %q", head)
	}
	got, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
	if err != nil || string(got) != html {
		t.Fatalf("body did not round-trip: %q %v", got, err)
	}
}
