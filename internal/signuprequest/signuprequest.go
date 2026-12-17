// Package signuprequest carries what a build's sign-up checks may need to know about the request that
// creates an account: where it came from and what the browser said about itself. Accounts are created
// deep in the datastore, inside a transaction, where there is no request; the handler that starts one
// puts this on the context. The core records none of it.
package signuprequest

import (
	"context"
	"net/http"
	"strings"
)

// DeviceIDHeader carries the random id a client made for itself, where the build's client sends one.
const DeviceIDHeader = "X-Device-Id"

// Info describes the request creating an account. The network fields are as received: a client can
// forge every X-Forwarded-For entry its own proxy did not add.
type Info struct {
	RemoteAddr    string
	ForwardedFor  []string // entries in order, the nearest proxy's last
	DeviceID      string
	EmailVerified bool
}

type key struct{}

// With returns ctx carrying the request's Info. emailVerified is whether the address is known to be
// the person's own.
func With(ctx context.Context, r *http.Request, emailVerified bool) context.Context {
	info := Info{RemoteAddr: r.RemoteAddr, DeviceID: strings.TrimSpace(r.Header.Get(DeviceIDHeader)), EmailVerified: emailVerified}
	for _, h := range r.Header.Values("X-Forwarded-For") {
		for _, e := range strings.Split(h, ",") {
			if e = strings.TrimSpace(e); e != "" {
				info.ForwardedFor = append(info.ForwardedFor, e)
			}
		}
	}
	return context.WithValue(ctx, key{}, info)
}

// From returns the Info on ctx. ok is false for an account not created by a request.
func From(ctx context.Context) (Info, bool) {
	info, ok := ctx.Value(key{}).(Info)
	return info, ok
}
