package browser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClickRisk(t *testing.T) {
	button := func(name string) Element { return Element{Tag: "button", Role: "button", Name: name, Lang: "en"} }
	link := func(name string) Element {
		return Element{Tag: "a", Role: "link", Name: name, Href: "https://x.test/", Navigates: true, Lang: "en"}
	}
	tests := []struct {
		name string
		el   Element
		asks bool
	}{
		{"plain button", button("Next month"), false},
		{"menu button", button("Menu"), false},
		{"add to cart changes nothing yet", button("Add to cart"), false},
		{"bare cancel backs out", button("Cancel"), false},
		{"buy", button("Buy now"), true},
		{"place order", button("Place your order"), true},
		{"checkout in one word", button("Checkout"), true},
		{"check out in two", button("Check out"), true},
		{"send", button("Send"), true},
		{"delete", button("Delete conversation"), true},
		{"cancel something", button("Cancel subscription"), true},
		{"accept", button("Accept all"), true},
		{"sort by order date", button("Sort by order date"), false},
		{"word inside another word", button("Borders"), false},
		{"any submit, whatever it says", Element{Tag: "button", Role: "button", Name: "Next", Submits: true, Lang: "en"}, true},
		{"search submit", Element{Tag: "button", Role: "button", Name: "Go", Submits: true, Search: true, Lang: "en"}, false},
		{"no name", button(""), true},
		{"other site's frame", Element{Opaque: true}, true},
		{"not in English", Element{Tag: "button", Role: "button", Name: "Jetzt kaufen", Lang: "de-DE"}, true},
		{"undeclared language, other script", Element{Tag: "button", Role: "button", Name: "Купить"}, true},
		{"undeclared language, plain", Element{Tag: "button", Role: "button", Name: "Next"}, false},
		{"link navigates", link("Shoes"), false},
		{"link in another language only navigates", Element{Tag: "a", Name: "Schuhe", Href: "https://x.test/", Navigates: true, Lang: "de"}, false},
		{"link that runs a script", Element{Tag: "a", Name: "Schuhe", Href: "https://x.test/#", Lang: "de"}, true},
		{"a label over the text", Element{Tag: "button", Role: "button", Name: "Details", Says: []string{"Details", "Buy now"}, Lang: "en"}, true},
		{"menu option that acts", Element{Tag: "div", Role: "option", Name: "Delete account", Lang: "en"}, true},
		{"shows and then acts", button("Read and accept terms"), true},
		{"page text", Element{Tag: "p", Plain: true, Name: "Hallo", Lang: "de"}, false},
		{"link that acts", link("Delete"), true},
		{"headline that contains a word", link("How to order wine without looking lost at dinner"), false},
		{"see orders", link("View order history"), false},
		{"checkbox", Element{Tag: "input", Type: "checkbox", Role: "checkbox", Name: "I agree", Lang: "en"}, false},
		{"text field", Element{Tag: "input", Role: "textbox", Name: "Message", Editable: true, Lang: "en"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.asks, ClickRisk(tt.el) != "", "risk: %q", ClickRisk(tt.el))
		})
	}
}

func TestKeyRisk(t *testing.T) {
	field := Element{Tag: "input", Editable: true, Lang: "en"}
	search := Element{Tag: "input", Editable: true, Search: true, Lang: "en"}
	buy := Element{Tag: "button", Role: "button", Name: "Buy", Lang: "en"}
	assert.NotEmpty(t, KeyRisk("Enter", field), "Enter sends a form or a message")
	assert.Empty(t, KeyRisk("Enter", search))
	assert.Empty(t, KeyRisk("Space", field), "a space in a field is text")
	assert.NotEmpty(t, KeyRisk("Space", buy), "Space presses a button")
	assert.NotEmpty(t, KeyRisk("Enter", buy))
	assert.Empty(t, KeyRisk("Tab", field))
}

func TestSite(t *testing.T) {
	for raw, want := range map[string]string{
		"https://www.example.com/a":      "example.com",
		"https://shop.example.co.uk":     "example.co.uk",
		"https://alice.github.io/x":      "alice.github.io",
		"https://bob.github.io/x":        "bob.github.io",
		"https://example.com.evil.test/": "evil.test",
		"http://127.0.0.1:8080/":         "127.0.0.1:8080",
		"about:blank":                    "",
		"chrome-error://chromewebdata/":  "",
	} {
		assert.Equal(t, want, Site(raw), raw)
	}
}

func TestCheckURL(t *testing.T) {
	for raw, want := range map[string]string{
		"example.com":           "https://example.com",
		"localhost:3000/x":      "https://localhost:3000/x",
		" http://example.com/ ": "http://example.com/",
	} {
		got, err := CheckURL(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got)
	}
	for _, raw := range []string{"", "file:///etc/passwd", "chrome://settings", "javascript:alert(1)", "data:text/html,x",
		"view-source:https://x.test", "about:blank", "https://user:pw@example.com", "https://"} {
		_, err := CheckURL(raw)
		assert.Error(t, err, raw)
	}
	got, err := AddressOrSearch("best tacos near me")
	require.NoError(t, err)
	assert.Equal(t, "https://duckduckgo.com/?q=best+tacos+near+me", got)
	_, err = AddressOrSearch("file:///etc/passwd")
	assert.Error(t, err)
}
