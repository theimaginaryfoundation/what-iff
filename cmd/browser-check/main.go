// Command browser-check opens a list of sites through the configured browser host and reports how
// each one treats it, to choose a host for the shared browser on evidence (ADR 0x066 §2). It visits
// each page once and does nothing on it.
//
//	BROWSER_HOST=chromium go run ./cmd/browser-check -sites my-sites.txt
//	BROWSER_HOST=cloudflare BROWSER_CLOUDFLARE_ACCOUNT_ID=... BROWSER_CLOUDFLARE_API_TOKEN=... go run ./cmd/browser-check
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/browser"
	"go.uber.org/zap"
)

func main() {
	path := flag.String("sites", "scripts/browser-check-sites.txt", "file with one address per line (# comments allowed)")
	at := flag.Int("at-once", 3, "how many sites to open at a time")
	settle := flag.Duration("settle", 4*time.Second, "how long to let a page that checks the browser finish")
	flag.Parse()
	if err := run(*path, max(*at, 1), *settle); err != nil {
		fmt.Fprintln(os.Stderr, "browser-check:", err)
		os.Exit(1)
	}
}

func run(path string, atOnce int, settle time.Duration) error {
	sites, err := readSites(path)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	host, proxyAddr, err := browser.HostFromEnv()
	if err != nil {
		return err
	}
	if proxyAddr != "" {
		go func() {
			if err := browser.NewGuardProxy(zap.NewNop()).Serve(ctx, proxyAddr); err != nil {
				fmt.Fprintln(os.Stderr, "browser-check: the proxy stopped:", err)
				stop()
			}
		}()
	}

	results := make([]browser.SiteCheck, len(sites))
	slots := make(chan struct{}, atOnce)
	var wg sync.WaitGroup
	for i, site := range sites {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			siteCtx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			results[i] = browser.CheckSite(siteCtx, host, site, settle)
		}()
	}
	wg.Wait()

	fmt.Printf("# Browser check: %s\n\n%s\n\n| Site | Result | Status | Title or error |\n|---|---|---|---|\n", host.Name(), time.Now().Format(time.RFC3339))
	totals := map[browser.Verdict]int{}
	for i, r := range results {
		totals[r.Verdict]++
		note := r.Title
		if r.Detail != "" {
			note = r.Detail
		}
		fmt.Printf("| %s | %s | %d | %s |\n", sites[i], r.Verdict, r.Status, strings.ReplaceAll(note, "|", "\\|"))
	}
	fmt.Printf("\n%d answered, %d challenged (a person can solve it in the pane), %d refused, %d failed\n",
		totals[browser.Answered], totals[browser.Challenged], totals[browser.Refused], totals[browser.Failed])
	return nil
}

func readSites(path string) ([]string, error) {
	f, err := os.Open(path) // #nosec G304 -- the operator's own list
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var sites []string
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if line := strings.TrimSpace(lines.Text()); line != "" && !strings.HasPrefix(line, "#") {
			sites = append(sites, line)
		}
	}
	if len(sites) == 0 && lines.Err() == nil {
		return nil, fmt.Errorf("%s lists no sites", path)
	}
	return sites, lines.Err()
}
