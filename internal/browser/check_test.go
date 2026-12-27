package browser

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"go.uber.org/zap"
)

func TestJudge(t *testing.T) {
	long := strings.Repeat("Bread, milk and eggs. ", 100)
	for _, tc := range []struct {
		status      int
		title, text string
		want        Verdict
	}{
		{200, "Shop", "Welcome", Answered},
		{200, "Just a moment...", "", Challenged},
		{403, "shop.test", "Please verify you are a human", Challenged},
		{200, "Please verify that you are a real user", "", Challenged},
		{403, "Access Denied", "You don't have permission", Refused},
		{429, "", "", Refused},
		{402, "", "", Refused},
		{404, "Not here", "", Failed},
		{200, "How captchas work", "", Challenged},
		{200, "News", long + "Our captcha story", Answered},
	} {
		assert.Equal(t, tc.want, judge(tc.status, tc.title, tc.text), "%d %q", tc.status, tc.title)
	}
}

func TestCheckSite(t *testing.T) {
	r := newRig(t)
	proxy := httptest.NewServer(newGuardProxy(zap.NewNop(), netguard.PublicOrLoopbackControl))
	t.Cleanup(proxy.Close)
	host, err := NewChromiumHost(realBrowser.endpoint, proxy.URL)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	assert.Equal(t, SiteCheck{Verdict: Answered, Status: 200, Title: "Second"}, CheckSite(ctx, host, r.site.URL+"/next", 0))
	got := CheckSite(ctx, host, "file:///etc/passwd", 0)
	assert.Equal(t, Failed, got.Verdict)
}
