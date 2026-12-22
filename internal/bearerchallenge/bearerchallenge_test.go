package bearerchallenge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParams(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   map[string]string
		ok     bool
	}{
		{`Bearer resource_metadata="https://a.example/prm", scope="a b"`, map[string]string{"resource_metadata": "https://a.example/prm", "scope": "a b"}, true},
		{`Basic realm="x", Bearer error="invalid_token", resource_metadata="u"`, map[string]string{"error": "invalid_token", "resource_metadata": "u"}, true},
		{`bearer scope=read`, map[string]string{"scope": "read"}, true},
		{`Bearer scope="a", DPoP algs="ES256"`, map[string]string{"scope": "a"}, true},
		{`Bearer realm="say \"hi\""`, map[string]string{"realm": `say "hi"`}, true},
		{`Bearer`, map[string]string{}, true},
		{`Basic realm="x"`, nil, false},
		{`NotBearer x="y"`, nil, false},
	} {
		got, ok := Params(tc.header)
		assert.Equal(t, tc.ok, ok, tc.header)
		if tc.ok {
			assert.Equal(t, tc.want, got, tc.header)
		}
	}
}
