package datastore

import (
	"context"
	"errors"
	"testing"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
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

// TestExternalSignupFollowsPolicy links an implementation that never mentions the policy, as a
// build's own would: the datastore must refuse the account for it.
func TestExternalSignupFollowsPolicy(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newUserTestDatastore(t)
	defer cleanup()

	prev := getOrCreateExternalUser
	defer func() { getOrCreateExternalUser = prev }()
	getOrCreateExternalUser = func(ctx context.Context, d *Datastore, _, username, email, _, _ string) (*ent.User, error) {
		tx, err := d.dbClient.Tx(ctx)
		if err != nil {
			return nil, err
		}
		u, err := tx.User.Query().Where(user.EmailEqualFold(email)).Only(ctx)
		if err == nil { // link: an update, not a sign-up
			u, err = u.Update().SetFirstName("Linked").Save(ctx)
		} else if ent.IsNotFound(err) {
			u, err = tx.User.Create().SetUsername(username).SetEmail(email).SetPasswordHash("x").Save(ctx)
		}
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		return u, tx.Commit()
	}
	signIn := func(name, email string) (*ent.User, error) {
		return ds.GetOrCreateExternalUser(ctx, "sub-"+name, name, email, "", "")
	}

	if _, err := signIn("early", "early@other.test"); err != nil {
		t.Fatalf("no policy must accept everyone: %v", err)
	}
	p, err := signup.ParseDomains("example.com")
	if err != nil {
		t.Fatal(err)
	}
	ds.SetSignupPolicy(p)

	if _, err := signIn("outsider", "outsider@other.test"); !errors.Is(err, ErrSignupRestricted) {
		t.Fatalf("got %v, want ErrSignupRestricted", err)
	}
	if n := ds.dbClient.User.Query().Where(user.Username("outsider")).CountX(ctx); n != 0 {
		t.Fatalf("a refused sign-up left %d users", n)
	}
	if _, err := signIn("insider", "insider@Example.com"); err != nil {
		t.Fatalf("allowed domain refused: %v", err)
	}
	if u, err := signIn("early", "early@other.test"); err != nil || u.FirstName != "Linked" {
		t.Fatalf("an existing account on a refused domain must still sign in: %v", err)
	}
	// Not a sign-up: the seed and administrators create users directly.
	if _, err := ds.dbClient.User.Create().SetUsername("staff").SetEmail("staff@other.test").SetPasswordHash("x").Save(ctx); err != nil {
		t.Fatalf("a user created outside sign-up must not be checked: %v", err)
	}
}
