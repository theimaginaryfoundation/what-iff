// Package signup decides who may create an account on this deployment.
package signup

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrRestricted is returned when an email's domain isn't one the deployment accepts sign-ups from.
var ErrRestricted = errors.New("sign-up is limited to approved email domains")

// Policy is the deployment's sign-up rule. The zero value accepts every address.
// A Policy is immutable once built by ParseDomains, so it is safe to copy and share by value.
type Policy struct {
	domains []string
}

// ParseDomains reads a comma-separated list of email domains (SIGNUP_ALLOWED_DOMAINS), e.g.
// "example.com, example.org". A leading "@" is allowed, and repeats are dropped. Matching is exact
// and case-insensitive: "example.com" does not admit "mail.example.com". A domain must contain a
// dot, so single-label names such as "localhost" or "corp" are rejected. An internationalized domain
// matches only the form it is written in; list both forms to accept both. An empty list accepts
// every address.
func ParseDomains(raw string) (Policy, error) {
	var p Policy
	for _, part := range strings.Split(raw, ",") {
		d := strings.ToLower(strings.TrimSpace(part))
		d = strings.TrimPrefix(d, "@")
		if d == "" {
			continue
		}
		// A single-label name (corp, lan) is not a domain anyone has a public mailbox on, so it is
		// far more likely a typo than an intent; refuse it rather than lock out every sign-up.
		if strings.ContainsAny(d, "@ ") || !strings.Contains(d, ".") {
			return Policy{}, fmt.Errorf("signup: %q is not an email domain (one with at least one dot, like example.com)", strings.TrimSpace(part))
		}
		if !slices.Contains(p.domains, d) {
			p.domains = append(p.domains, d)
		}
	}
	return p, nil
}

// Restricted reports whether the policy limits sign-ups at all.
func (p Policy) Restricted() bool { return len(p.domains) > 0 }

// Domains returns the accepted domains, for logs.
func (p Policy) Domains() []string { return append([]string(nil), p.domains...) }

// Allows reports whether an account may be created for email.
func (p Policy) Allows(email string) bool {
	if !p.Restricted() {
		return true
	}
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	domain := strings.ToLower(strings.TrimSpace(email[at+1:]))
	for _, d := range p.domains {
		if domain == d {
			return true
		}
	}
	return false
}

// Check returns ErrRestricted when the policy doesn't allow email.
func (p Policy) Check(email string) error {
	if p.Allows(email) {
		return nil
	}
	return ErrRestricted
}
