package browser

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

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
	// Says is all the control says of itself (its label, its text, its title), and the controls
	// around it, which get the click too.
	Says []string `json:"says"`
	Href string   `json:"href"`
	// Navigates is a plain link to another page.
	Navigates bool `json:"navigates"`
	// Plain is a part of the page that isn't a control and doesn't look like one.
	Plain bool `json:"plain"`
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
	// Fields is what its form holds now, or, outside a form, what is written near it. MoreFields
	// counts those left out. Digest stands for all of it in full.
	Fields     []Field `json:"fields"`
	MoreFields int     `json:"moreFields"`
	Digest     string  `json:"digest"`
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
	if name == "" && e.Plain {
		return "a blank part of the page"
	}
	if name == "" {
		return "a " + kind + " with no name"
	}
	return "“" + strings.NewReplacer("<", "‹", ">", "›").Replace(name) + "”"
}

// isField is a form's own field: pressing it only changes what the form holds.
func (e Element) isField() bool {
	return e.Editable || e.Tag == "select" || (e.Tag == "input" && (e.Type == "checkbox" || e.Type == "radio" || e.Type == "range"))
}

// isChoice is a control the page made that says it is a choice and not a button.
func (e Element) isChoice() bool {
	switch e.Role {
	case "checkbox", "radio", "switch", "tab", "option", "combobox", "listbox", "slider", "spinbutton", "treeitem":
		return true
	}
	return e.Tag == "option"
}

// isBigStep reports whether anything the control says names a big step.
func (e Element) isBigStep() bool {
	return commits(e.Name) || slices.ContainsFunc(e.Says, commits)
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
	// The commonest elsewhere, for pages that don't say they aren't in English.
	`comprar`, `pagar`, `enviar`, `eliminar`, `borrar`, `reservar`, `aceptar`, `confirmar`, `aceitar`, `acheter`, `payer`, `commander`,
	`envoyer`, `supprimer`, `r[ée]server`, `accepter`, `confirmer`, `kaufen`, `bezahlen`, `bestellen`, `senden`, `l[öo]schen`,
	`buchen`, `akzeptieren`, `best[äa]tigen`, `acquista`, `paga`, `invia`, `elimina`, `prenota`, `accetta`, `conferma`, `kopen`, `betalen`,
	`verzenden`, `verwijderen`,
}, "|") + `)\b`)

// navigationWords are names that contain one of the words above and only show something.
var navigationWords = regexp.MustCompile(`(?i)^\s*(apply filters?|reset filters?|sort by|filter by|order by|view|see|show|read|browse|find|track|my)\b`)

var andThen = regexp.MustCompile(`(?i)\band\b|\bthen\b|[&+,;]`)

// commits reports whether a control's words name a big step.
func commits(words string) bool {
	if !bigStepWords.MatchString(words) {
		return false
	}
	if !navigationWords.MatchString(words) {
		return true
	}
	// "Read and accept" does more than show something.
	for _, part := range andThen.Split(words, -1)[1:] {
		if bigStepWords.MatchString(part) {
			return true
		}
	}
	return false
}

// Risk is why an action needs the person's yes; empty when it doesn't.
type Risk string

const riskBigStep Risk = "Its name says it does something that may be hard to undo."

// ClickRisk is the risk of pressing e.
func ClickRisk(e Element) Risk {
	acts := e.isBigStep()
	switch {
	case e.Opaque:
		return "It is in a part of the page that can't be checked."
	case e.Submits && (!e.Search || acts):
		return "It sends a form."
	case e.isField(), e.Search:
		return ""
	case e.Navigates:
		// Following a link only navigates; one that says it acts may act. A long one is a headline.
		if acts && len(strings.Fields(e.Name)) <= 5 {
			return riskBigStep
		}
		return ""
	case acts:
		return riskBigStep
	case e.isChoice(), e.Plain:
		return ""
	case strings.TrimSpace(e.Name) == "":
		return "It has no name, so what it does can't be told."
	case !english(e.Lang, e.Name):
		return "It isn't in English, so what it does can't be told."
	}
	return ""
}

// KeyRisk is the risk of pressing key with e focused. Enter in a field sends its form, or in many
// apps the message being written, form or not.
func KeyRisk(key string, e Element) Risk {
	pressed := e.Role == "button" || e.Tag == "button" || e.Tag == "a" || e.Tag == "summary"
	switch {
	case key == "Enter" && e.Search && !e.Submits:
		return ""
	case key == "Enter" && !pressed && (e.Editable || e.InForm):
		return "Enter here may send what was typed or chosen."
	case key == "Space" && e.Editable:
		return ""
	case key == "Enter" || key == "Space":
		return ClickRisk(e)
	}
	return ""
}

// english reports whether the words above can be expected to work on a name: the page says it is
// in English or says nothing, and the name is in the Latin alphabet.
func english(lang, name string) bool {
	for _, r := range name {
		if unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) {
			return false
		}
	}
	lang = strings.ToLower(strings.TrimSpace(lang))
	return lang == "" || lang == "en" || strings.HasPrefix(lang, "en-") || strings.HasPrefix(lang, "en_")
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

// shorten cuts s and says how much is missing.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + fmt.Sprintf("… (%d more characters)", len(r)-n)
	}
	return s
}
