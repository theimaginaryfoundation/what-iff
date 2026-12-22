package datastore

import (
	"context"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/signup"
)

// ErrSignupRestricted is returned when a new account's email domain isn't one the deployment
// accepts sign-ups from (signup.ErrRestricted).
var ErrSignupRestricted = signup.ErrRestricted

// SetSignupPolicy sets which email domains may get a new account (SIGNUP_ALLOWED_DOMAINS).
// Call it once during setup, before the datastore is shared: it is a plain write that also adds a
// hook to the client, and later reads (from request handlers) take no lock.
func (d *Datastore) SetSignupPolicy(p signup.Policy) {
	d.signupPolicy = p
	if p.Restricted() && d.dbClient != nil {
		d.dbClient.User.Use(d.enforceSignupPolicy)
	}
}

// CheckSignupAllowed returns ErrSignupRestricted when email may not get a new account. Signing in
// to an existing account, or linking one, is not a sign-up and is not checked.
func (d *Datastore) CheckSignupAllowed(email string) error { return d.signupPolicy.Check(email) }

type signupPolicyCheckKey struct{}

// withSignupPolicyCheck marks ctx so that a user created under it must pass the sign-up policy.
func withSignupPolicyCheck(ctx context.Context) context.Context {
	return context.WithValue(ctx, signupPolicyCheckKey{}, true)
}

// enforceSignupPolicy refuses to create a user the policy does not allow, when ctx asks for the
// check. Accounts are created for external identities by code a build links in; checking the write
// itself means that code cannot forget to. Users created any other way (the seed, an
// administrator) are not sign-ups and are left alone; local registration checks in its handler.
func (d *Datastore) enforceSignupPolicy(next ent.Mutator) ent.Mutator {
	return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
		if um, ok := m.(*ent.UserMutation); ok && m.Op().Is(ent.OpCreate) && ctx.Value(signupPolicyCheckKey{}) != nil {
			email, _ := um.Email()
			if err := d.CheckSignupAllowed(email); err != nil {
				return nil, err
			}
		}
		return next.Mutate(ctx, m)
	})
}
