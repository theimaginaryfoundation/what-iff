package models

import "testing"

func TestEntityLinkName(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Dana Lee", "Dana Lee"},
		{"  Dana   Lee ", "Dana Lee"},
		{"Dana Lee|Dana", "Dana Lee"},
		{"Project Orchard | the orchard | again", "Project Orchard"},
		{"|only shown", ""},
	} {
		if got := EntityLinkName(tc.in); got != tc.want {
			t.Errorf("EntityLinkName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
