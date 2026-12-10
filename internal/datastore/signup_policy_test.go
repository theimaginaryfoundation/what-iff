package datastore

import (
	"errors"
	"testing"

	"github.com/theimaginaryfoundation/what-iff/internal/signup"
)

func TestCheckSignupAllowed(t *testing.T) {
	d := &Datastore{}
	if err := d.CheckSignupAllowed("anyone@anywhere.test"); err != nil {
		t.Fatalf("no policy set must accept everyone, got %v", err)
	}
	p, err := signup.ParseDomains("example.com")
	if err != nil {
		t.Fatal(err)
	}
	d.SetSignupPolicy(p)
	if err := d.CheckSignupAllowed("dee@example.com"); err != nil {
		t.Fatalf("allowed domain refused: %v", err)
	}
	if err := d.CheckSignupAllowed("dee@other.test"); !errors.Is(err, ErrSignupRestricted) {
		t.Fatalf("got %v, want ErrSignupRestricted", err)
	}
}
