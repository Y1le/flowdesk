package main

import (
	"net/http"
	"testing"
)

func TestPublicDestinations(t *testing.T) {
	for _, raw := range []string{"http://example.org", "https://localhost/", "https://127.0.0.1/", "https://[::1]/", "https://[::ffff:10.1.2.3]/", "https://192.168.1.1", "https://169.254.169.254", "https://[fc00::1234]", "https://[64:ff9b::a00:1]", "https://100.64.0.1/", "https://example.org/?token=xyz", "https://user:pass@example.org/", "https://server.local", "https://example.org:99999"} {
		if publicEndpoint(raw) {
			t.Fatal("invalid target", raw)
		}
	}
	for _, raw := range []string{"https://partner.example.org/callback", "https://events.example.org:8443/public", "https://[2606:4700:4700::1111]/"} {
		if !publicEndpoint(raw) {
			t.Fatal("valid target rejected", raw)
		}
	}
	c := publicClient()
	if c.CheckRedirect(nil, nil) != http.ErrUseLastResponse || c.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("redirect or proxy")
	}
	if conn, e := publicDial(t.Context(), "tcp", "127.0.0.1:443"); e == nil || conn != nil || e.Error() != "public address required" {
		t.Fatal("wrong dial boundary", e)
	}
}
