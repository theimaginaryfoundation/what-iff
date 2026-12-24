package browser

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// The rules for what the agent may do (ADR 0x066 §5). They read what is on the page, never what
// the model says about it.

// Element is a control as found on the page (describeJS).
type Element struct {
	Tag  string `json:"tag"`
	Type string `json:"type"`
	Role string `json:"role"`
	Name string `json:"name"`
	Href string `json:"href"`
	// Editable takes typed text; Secret holds something the agent must not type or read (a
	// password, a card number, a code, an ID number).
	Editable bool   `json:"editable"`
	Secret   bool   `json:"secret"`
	Disabled bool   `json:"disabled"`
	Value    string `json:"value"`
	// Submits is a control that sends its form; Search a form or field that only looks something up.
	Submits bool `json:"submits"`
	InForm  bool `json:"inForm"`
	Search  bool `json:"search"`
	// Lang is the page's declared language.
	Lang string `json:"lang"`
	// Opaque is a control nothing is known about: inside another site's frame, or a drawing.
	Opaque bool `json:"opaque"`
	// Fields is what the element's form holds now.
	Fields []Field `json:"fields"`
}

// Field is one filled-in field of a form.
type Field struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// Label is how a card or a message names the element.
func (e Element) Label() string {
	name := truncate(strings.Join(strings.Fields(e.Name), " "), 80)
	kind := e.Role
	if kind == "" {
		kind = e.Tag
	}
	if name == "" {
		return "a " + kind + " with no name"
	}
	return "“" + name + "”"
}

func (e Element) isLink() bool { return e.Tag == "a" && e.Href != "" }

// isToggle is a control that only changes a choice on the page.
func (e Element) isToggle() bool {
	switch e.Role {
	case "checkbox", "radio", "switch", "tab", "option", "combobox", "listbox", "slider", "spinbutton", "treeitem", "textbox", "searchbox":
		return true
	}
	return e.Editable || e.Tag == "select" || e.Tag == "option"
}

// bigStepWords in a control's name mean pressing it may commit the person to something.
var bigStepWords = regexp.MustCompile(`(?i)\b(` + strings.Join([]string{
	`buy`, `order`, `pay`, `payment`, `purchase`, `check\s?out`, `donate`, `transfer`, `withdraw`, `deposit`, `bid`, `tip`,
	`book`, `reserve`, `rsvp`, `schedule`, `enrol+`, `register`, `subscribe`, `unsubscribe`, `upgrade`, `downgrade`, `renew`,
	`send`, `submit`, `post`, `publish`, `share`, `reply`, `comment`, `tweet`, `message`, `invite`, `forward`, `call`,
	`delete`, `remove`, `erase`, `discard`, `empty`, `reset`, `deactivate`, `close\s+account`, `cancel\s+\w+`, `end\s+\w+`,
	`confirm`, `accept`, `agree`, `approve`, `authori[sz]e`, `allow`, `grant`, `consent`, `sign`, `apply`, `finish`, `complete`,
	`place`, `save`, `install`, `download`, `follow`, `block`, `report`, `vote`, `sign\s?up`, `log\s?out`, `sign\s?out`,
	`create\s+(an?\s+)?account`, `start\s+(\w+\s+){0,2}trial`,
}, "|") + `)\b`)

// navigationWords are names that contain one of the words above and only show something.
var navigationWords = regexp.MustCompile(`(?i)^\s*(apply filters?|reset filters?|sort by|filter by|order by|view|see|show|read|browse|find|track|my)\b`)

// Risk is why an action needs the person's yes; empty when it doesn't.
type Risk string

// ClickRisk is the risk of pressing e.
func ClickRisk(e Element) Risk {
	switch {
	case e.Opaque:
		return "It is in a part of the page that can't be checked."
	case e.Search:
		return ""
	case e.Submits:
		return "It sends a form."
	case e.isLink():
		// Following a link only navigates; one that says it acts may act.
		if bigStepWords.MatchString(e.Name) && !navigationWords.MatchString(e.Name) && len(strings.Fields(e.Name)) <= 5 {
			return "Its name says it does something that may be hard to undo."
		}
		return ""
	case e.isToggle():
		return ""
	case strings.TrimSpace(e.Name) == "":
		return "It has no name, so what it does can't be told."
	case !english(e.Lang, e.Name):
		return "The page isn't in English, so what it does can't be told."
	case bigStepWords.MatchString(e.Name) && !navigationWords.MatchString(e.Name):
		return "Its name says it does something that may be hard to undo."
	}
	return ""
}

// KeyRisk is the risk of pressing key with e focused. Enter in a field sends its form, or in many
// apps the message being written, form or not.
func KeyRisk(key string, e Element) Risk {
	switch key {
	case "Enter":
		if e.Editable {
			if e.Search {
				return ""
			}
			return "Enter here may send what was typed."
		}
		return ClickRisk(e)
	case "Space":
		if e.Editable {
			return ""
		}
		return ClickRisk(e)
	}
	return ""
}

// english reports whether the words above can be expected to work: the page says it is in English,
// or says nothing and the name is plain ASCII.
func english(lang, name string) bool {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang != "" {
		return lang == "en" || strings.HasPrefix(lang, "en-") || strings.HasPrefix(lang, "en_")
	}
	for _, r := range name {
		if r > 0x24F && r < 0x2000 { // letters outside the Latin alphabet
			return false
		}
	}
	return true
}

// Site is what a site approval covers: the address's registrable domain (shop.example.co.uk is
// example.co.uk), or the host itself where there is none.
func Site(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if net.ParseIP(host) != nil {
		return u.Host
	}
	if domain, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return domain
	}
	return u.Host
}

const maxURLBytes = 4000

// CheckURL returns the address to open for what was asked, or why it can't be. Only web pages
// open: file:, chrome:, data: and the like reach things that are not on the web.
func CheckURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("an address is needed")
	}
	if len(raw) > maxURLBytes {
		return "", fmt.Errorf("the address is too long")
	}
	if !strings.Contains(raw, "://") && !regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:[^0-9]`).MatchString(raw) {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("only web addresses (http or https) can be opened")
	}
	if u.User != nil {
		return "", fmt.Errorf("an address with a user name or password in it can't be opened")
	}
	return u.String(), nil
}

// AddressOrSearch is CheckURL for what a person types in the address bar: words become a search.
func AddressOrSearch(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	looksLikeAddress := strings.Contains(raw, "://") ||
		(!strings.ContainsAny(raw, " \t") && (strings.Contains(raw, ".") || strings.HasPrefix(raw, "localhost")))
	if raw != "" && !looksLikeAddress {
		return "https://duckduckgo.com/?q=" + url.QueryEscape(raw), nil
	}
	return CheckURL(raw)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
