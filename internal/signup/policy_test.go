package signup

import (
	"errors"
	"testing"
)

func TestParseDomains(t *testing.T) {
	p, err := ParseDomains(" Example.com, @example.org ,,example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Domains(); len(got) != 2 || got[0] != "example.com" || got[1] != "example.org" {
		t.Fatalf("domains = %v", got)
	}
	for _, bad := range []string{"person@example.com", "localhost", "exa mple.com"} {
		if _, err := ParseDomains(bad); err == nil {
			t.Errorf("ParseDomains(%q) accepted a non-domain", bad)
		}
	}
	if p, _ := ParseDomains(""); p.Restricted() {
		t.Error("an empty list must not restrict sign-ups")
	}
}

func TestAllows(t *testing.T) {
	p, err := ParseDomains("example.com")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{
		"dee@example.com":       true,
		"Dee@EXAMPLE.com":       true,
		" dee@example.com ":     true,
		"dee@mail.example.com":  false, // no subdomains
		"dee@example.com.evil":  false,
		"dee@notexample.com":    false,
		"example.com@evil.test": false, // the domain is what follows the last @
		"no-at-sign":            false,
		"":                      false,
	}
	for email, want := range cases {
		if got := p.Allows(email); got != want {
			t.Errorf("Allows(%q) = %v, want %v", email, got, want)
		}
	}
	if !errors.Is(p.Check("dee@other.test"), ErrRestricted) {
		t.Error("Check must return ErrRestricted for a refused address")
	}
	if (Policy{}).Check("anyone@anywhere.test") != nil {
		t.Error("the zero policy accepts every address")
	}
}
