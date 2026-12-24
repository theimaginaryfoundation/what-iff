package sharelink

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSignInVisitor(t *testing.T) {
	direct := Config{DirectConnections: true}
	header := Config{ClientIPHeader: "CloudFront-Viewer-Address"}
	secret := Config{ClientIPHeader: "CloudFront-Viewer-Address", ProxySecret: "s3cret"}
	for _, tt := range []struct {
		name                  string
		cfg                   Config
		remote, value, secret string
		want                  string // empty when the visitor is not known
	}{
		{"direct connection", direct, "203.0.113.7:443", "", "", "203.0.113.7/32"},
		{"IPv6 counts as its /64", direct, "[2001:db8::1]:443", "", "", "2001:db8::/64"},
		{"container gateway", direct, "172.18.0.1:5000", "", "", ""},
		{"shared address range", direct, "100.64.0.3:4000", "", "", ""},
		{"next to the shared range", direct, "100.128.0.3:4000", "", "", "100.128.0.3/32"},
		{"loopback proxy", direct, "127.0.0.1:5000", "", "", ""},
		{"loopback proxy over IPv6", direct, "[::1]:5000", "", "", ""},
		{"nothing said about proxies", Config{}, "203.0.113.7:443", "", "", ""},
		{"nothing said, with a forwarding header", Config{}, "162.158.10.4:443", "203.0.113.9:443", "", ""},
		{"address header behind a public proxy", header, "162.158.10.4:443", "203.0.113.9:443", "", "203.0.113.9/32"},
		{"address header missing behind a public proxy", header, "162.158.10.4:443", "", "", ""},
		{"public proxy that sent its secret but no address", secret, "162.158.10.4:443", "", "s3cret", ""},
		{"address header", header, "10.0.0.1:5000", "203.0.113.9:443", "", "203.0.113.9/32"},
		{"address header on a private network", header, "10.0.0.1:5000", "192.168.1.20:443", "", "192.168.1.20/32"},
		{"address header missing", header, "10.0.0.1:5000", "", "", ""},
		{"address header unreadable", header, "10.0.0.1:5000", "unknown", "", ""},
		{"private, not through the proxy", secret, "10.0.0.1:5000", "203.0.113.9:443", "wrong", ""},
		{"with the proxy's secret", secret, "10.0.0.1:5000", "203.0.113.9:443", "s3cret", "203.0.113.9/32"},
		{"not through the proxy", secret, "198.51.100.4:5000", "203.0.113.9:443", "", "198.51.100.4/32"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/user/login", nil)
			r.RemoteAddr = tt.remote
			if tt.value != "" {
				r.Header.Set("CloudFront-Viewer-Address", tt.value)
			}
			if tt.secret != "" {
				r.Header.Set(ProxySecretHeader, tt.secret)
			}
			got, ok := tt.cfg.SignInVisitor(r)
			require.Equal(t, tt.want != "", ok)
			require.Equal(t, tt.want, got)
		})
	}
}
