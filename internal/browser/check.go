package browser

import (
	"context"
	"encoding/json"
	"regexp"
	"sync"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/browser/cdp"
)

// Verdict is how a site treated the browser.
type Verdict string

const (
	// Answered: the page came.
	Answered Verdict = "answered"
	// Challenged: the site asks for a captcha or the like, which a person can do in the pane.
	Challenged Verdict = "challenged"
	// Refused: the site turned the browser away, with nothing to solve.
	Refused Verdict = "refused"
	// Failed: the page didn't load at all.
	Failed Verdict = "failed"
)

// SiteCheck is one site's result (cmd/browser-check).
type SiteCheck struct {
	Verdict Verdict
	Status  int
	Title   string
	Detail  string
}

var (
	challengeWords = regexp.MustCompile(`(?i)just a moment|verify(ing)? (that )?you are (a )?(human|real)|are you (a )?(human|robot)|not a robot|captcha|security (check|verification)|press (&|and) hold|checking your browser|unusual traffic`)
	refusalWords   = regexp.MustCompile(`(?i)access (to this page has been )?denied|you have been blocked|request (was )?blocked|forbidden|pardon our interruption`)
)

// judge reads a page the way a person would: by its status and what it says. A long page that
// mentions a captcha somewhere is still a page, so words count only where there is little else.
func judge(status int, title, text string) Verdict {
	short := len(text) < 1500
	switch {
	case challengeWords.MatchString(title) || (short && challengeWords.MatchString(text)):
		return Challenged
	case refusalWords.MatchString(title) || (short && refusalWords.MatchString(text)):
		return Refused
	case status == 401 || status == 402 || status == 403 || status == 429 || status == 503:
		return Refused
	case status >= 400:
		return Failed
	}
	return Answered
}

// CheckSite opens address once in a browser of its own and says how the site took it. settle is
// how long to let a challenge pass by itself.
func CheckSite(ctx context.Context, host Host, address string, settle time.Duration) SiteCheck {
	failed := func(err error) SiteCheck { return SiteCheck{Verdict: Failed, Detail: err.Error()} }
	address, err := CheckURL(address)
	if err != nil {
		return failed(err)
	}
	remote, err := host.Open(ctx)
	if err != nil {
		return failed(err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		_ = host.Close(closeCtx, remote)
	}()
	conn, err := host.Connect(ctx, remote)
	if err != nil {
		return failed(err)
	}
	page, err := attach(ctx, conn, remote)
	if err != nil {
		conn.Close()
		return failed(err)
	}
	defer page.Close()

	var mu sync.Mutex
	status := 0
	defer conn.OnEvent(func(e cdp.Event) {
		if e.Method != "Network.responseReceived" {
			return
		}
		var got struct {
			Type     string `json:"type"`
			FrameID  string `json:"frameId"`
			Response struct {
				Status int `json:"status"`
			} `json:"response"`
		}
		// The page's own document: its frame has the tab's id.
		if json.Unmarshal(e.Params, &got) == nil && got.Type == "Document" && got.FrameID == remote.TargetID {
			mu.Lock()
			status = got.Response.Status
			mu.Unlock()
		}
	})()
	if err := page.call(ctx, "Network.enable", nil, nil); err != nil {
		return failed(err)
	}
	if err := page.navigate(ctx, address); err != nil {
		return failed(err)
	}
	page.settle(ctx)
	select {
	case <-ctx.Done():
	case <-time.After(settle):
	}
	var seen struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	if err := page.eval(ctx, "({title: document.title, text: (document.body?.innerText ?? '').slice(0, 5000)})", &seen); err != nil {
		return failed(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return SiteCheck{Verdict: judge(status, seen.Title, seen.Text), Status: status, Title: truncate(seen.Title, 80)}
}
