package tools

import "testing"

func TestConfigurationAppendBlockBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, text, addition, sep, want string
	}{
		{"mode substring", "Partner is not vegan.", "vegan.", "\n", "Partner is not vegan.\nvegan."},
		{"skill substring", "Partner is not vegan.", "vegan.", "\n\n", "Partner is not vegan.\n\nvegan."},
		{"exact mode line", "First\nvegan.\nLast", "vegan.", "\n", "First\nvegan.\nLast"},
		{"exact paragraph", "First\n\nvegan.\n\nLast", "vegan.", "\n\n", "First\n\nvegan.\n\nLast"},
		{"multiline duplicate", "First\nSecond\nThird", "First\nSecond", "\n", "First\nSecond\nThird"},
		{"partial multiline", "First\nSecond extended", "First\nSecond", "\n", "First\nSecond extended\nFirst\nSecond"},
		{"windows line breaks", "First\r\nvegan.\r\nLast", "vegan.", "\n", "First\r\nvegan.\r\nLast"},
		{"empty", "", "vegan.", "\n", "vegan."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := AppendText(tc.text, tc.addition, tc.sep); got != tc.want {
				t.Fatalf("AppendText() = %q, want %q", got, tc.want)
			}
		})
	}
}
