package user

import "unicode/utf8"

const (
	// minPasswordLength is the length the web app's forms and create-superuser ask for.
	minPasswordLength = 8
	// maxPasswordBytes is the most bcrypt hashes; it refuses anything longer.
	maxPasswordBytes = 72
)

// newPasswordProblem says why a password cannot be set, or "" when it can. It applies to passwords
// being set only: an account that already has a shorter one still signs in with it.
func newPasswordProblem(password string) string {
	switch {
	case utf8.RuneCountInString(password) < minPasswordLength:
		return "Password must be at least 8 characters"
	case len(password) > maxPasswordBytes:
		return "Password is too long"
	}
	return ""
}
