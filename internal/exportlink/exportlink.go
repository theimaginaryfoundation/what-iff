// Package exportlink mints and checks the download links emailed for account and files exports.
//
// A presigned S3 URL stops working when the credentials that signed it expire. On ECS those are
// the task role's temporary credentials, which rotate every few hours, so a link promised for 24
// hours could die much sooner. Instead, the email carries a link to the API holding a signed token
// (the object key and an expiry). Opening it shows a page that starts the download from a freshly
// presigned URL, which only has to live a few minutes (handlers/accountexport serves both). Like the
// presigned URL before it, the token is the only credential: access to the app alone still cannot fetch an
// export, because the link is only ever sent by email.
package exportlink

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// RoutePrefix is the API path the links point at, below the public API URL.
const RoutePrefix = "/export-download/"

var (
	// ErrInvalid is a token that is malformed or not signed by this server.
	ErrInvalid = errors.New("invalid export download token")
	// ErrExpired is a genuine token past its expiry.
	ErrExpired = errors.New("export download link has expired")
)

// Signer mints and verifies export download tokens.
type Signer struct {
	key     []byte
	baseURL string
	now     func() time.Time
}

// New returns a Signer whose links start with publicAPIURL (the API's public address, e.g.
// https://app.example.com/api), keyed from the server's signing secret (JWT_SECRET) for this use
// only. It returns nil when either is empty: the caller then keeps emailing presigned URLs.
func New(secret, publicAPIURL string) *Signer {
	secret = strings.TrimSpace(secret)
	publicAPIURL = strings.TrimRight(strings.TrimSpace(publicAPIURL), "/")
	if secret == "" || publicAPIURL == "" {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("what-iff export download v1"))
	return &Signer{key: mac.Sum(nil), baseURL: publicAPIURL, now: time.Now}
}

// claims is the token payload. Short field names keep the link short.
type claims struct {
	Key     string `json:"k"`
	Expires int64  `json:"e"`
}

// Link returns the download URL for the export object at key, valid until expires.
func (s *Signer) Link(key string, expires time.Time) (string, error) {
	tok, err := s.Token(key, expires)
	if err != nil {
		return "", err
	}
	return s.baseURL + RoutePrefix + tok, nil
}

// Token is the signed token for key: base64url(payload) "." base64url(HMAC-SHA256(payload)).
func (s *Signer) Token(key string, expires time.Time) (string, error) {
	payload, err := json.Marshal(claims{Key: key, Expires: expires.Unix()})
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return body + "." + base64.RawURLEncoding.EncodeToString(s.sign(body)), nil
}

// Verify checks token and returns the object key it grants. A token whose signature does not
// match is ErrInvalid; a genuine one past its expiry is ErrExpired.
func (s *Signer) Verify(token string) (string, error) {
	body, sig, ok := strings.Cut(token, ".")
	if !ok || body == "" || sig == "" {
		return "", ErrInvalid
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.sign(body)) {
		return "", ErrInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return "", ErrInvalid
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil || c.Key == "" {
		return "", ErrInvalid
	}
	if !s.now().Before(time.Unix(c.Expires, 0)) {
		return "", ErrExpired
	}
	return c.Key, nil
}

func (s *Signer) sign(body string) []byte {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(body))
	return mac.Sum(nil)
}
