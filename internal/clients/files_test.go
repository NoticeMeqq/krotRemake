package clients

import (
	"strings"
	"testing"
)

func TestSubCardIncyImport(t *testing.T) {
	const feed = "https://vpn.example/u/combined"
	const compat = "https://vpn.example/u/compat"
	for _, tc := range []struct {
		name string
		sub  SubCard
		qr   string
		link string
	}{
		{"combined", SubCard{SubURL: feed, CompatURL: compat}, feed, "incy://import/" + feed},
		{"proxies only", SubCard{SubURL: compat}, compat, "incy://import/" + compat},
		{"no subscription", SubCard{Links: []string{"vless://fixture"}}, "vless://fixture", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := SubCardOf("ru", tc.sub)
			if card.IncyURL != tc.link || card.QR != tc.qr {
				t.Fatalf("incorrect INCY link or share QR: %q, %q", card.IncyURL, card.QR)
			}
			if tc.link != "" && !strings.Contains(card.Body, "\n"+tc.link+"\n") {
				t.Fatal("export is missing the INCY import link")
			}
			if tc.sub.CompatURL != "" && !strings.Contains(card.Body, "\n"+tc.sub.CompatURL+"\n") {
				t.Fatal("export is missing the regular compatibility link")
			}
		})
	}
}
