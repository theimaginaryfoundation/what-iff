package user

import "net/mail"

// maxEmailLength is the width of the users.email column.
const maxEmailLength = 255

// validEmail reports whether s is one bare address, such as "ada@example.com".
func validEmail(s string) bool {
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Address == s && len(s) <= maxEmailLength
}
