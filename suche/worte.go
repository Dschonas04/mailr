package suche

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// maxWort: längere Zeichenketten sind Kennungen und Kodiertes, keine Wörter.
const maxWort = 40

// Falten macht aus einem Wort die Form, in der es im Index steht: klein, ohne
// Akzente, Umlaute ausgeschrieben. „Größe“, „GROESSE“ und „größe“ sind gleich.
func Falten(s string) string {
	einfach := true
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= utf8.RuneSelf || (c >= 'A' && c <= 'Z') {
			einfach = false
			break
		}
	}
	if einfach {
		return s
	}
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	// NFC zuerst: aus „a“ + Punkte wird „ä“, sonst ginge der Umlaut verloren.
	s = norm.NFC.String(s)
	var b strings.Builder
	for _, r := range s {
		switch r = unicode.ToLower(r); r {
		case 'ä':
			b.WriteString("ae")
		case 'ö':
			b.WriteString("oe")
		case 'ü':
			b.WriteString("ue")
		case 'ß':
			b.WriteString("ss")
		default:
			if r < utf8.RuneSelf {
				b.WriteByte(byte(r))
				continue
			}
			for _, z := range norm.NFKD.String(string(r)) {
				if !unicode.Is(unicode.Mn, z) {
					b.WriteRune(unicode.ToLower(z))
				}
			}
		}
	}
	return b.String()
}

func wortzeichen(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r)
}

// zerlege ruft f für jedes Wort in s auf, mit Beginn und Ende im Original.
func zerlege(s string, f func(wort string, von, bis int) bool) {
	start := -1
	for i, r := range s {
		if wortzeichen(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if !f(s[start:i], start, i) {
				return
			}
			start = -1
		}
	}
	if start >= 0 {
		f(s[start:], start, len(s))
	}
}

// Worte zerlegt einen Text in gefaltete Wörter.
func Worte(s string) []string {
	var aus []string
	zerlege(s, func(w string, _, _ int) bool {
		if len(w) <= maxWort*2 {
			if g := Falten(w); g != "" && len(g) <= maxWort {
				aus = append(aus, g)
			}
		}
		return true
	})
	return aus
}

// abstand ist die Zahl der Tippfehler zwischen a und b (einfügen, weglassen,
// ersetzen, Nachbarn vertauschen). Über grenze hinaus wird nicht gezählt.
func abstand(a, b string, grenze int) int {
	if d := len(a) - len(b); d > grenze || -d > grenze {
		return grenze + 1
	}
	var puffer [3][maxWort + 2]int
	vorvor, vor, jetzt := puffer[0][:], puffer[1][:], puffer[2][:]
	for j := 0; j <= len(b); j++ {
		vor[j] = j
	}
	for i := 1; i <= len(a); i++ {
		jetzt[0] = i
		kleinst := i
		for j := 1; j <= len(b); j++ {
			k := 1
			if a[i-1] == b[j-1] {
				k = 0
			}
			w := min(vor[j]+1, jetzt[j-1]+1, vor[j-1]+k)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				w = min(w, vorvor[j-2]+1)
			}
			jetzt[j] = w
			kleinst = min(kleinst, w)
		}
		if kleinst > grenze {
			return grenze + 1
		}
		vorvor, vor, jetzt = vor, jetzt, vorvor
	}
	return vor[len(b)]
}

// Stueck ist ein Teil eines Ausschnitts, Treffer markiert die Fundstelle.
type Stueck struct {
	Text    string `json:"t"`
	Treffer bool   `json:"m,omitempty"`
}

// Ausschnitt schneidet aus text die Umgebung der ersten Fundstelle und
// markiert darin alle Wörter, die passt annimmt.
func Ausschnitt(text string, passt func(gefaltet string) bool, laenge int) []Stueck {
	erste := -1
	if passt != nil {
		zerlege(text, func(w string, von, _ int) bool {
			if len(w) <= maxWort*2 && passt(Falten(w)) {
				erste = von
				return false
			}
			return true
		})
	}
	start := 0
	if erste > laenge/3 {
		start = erste - laenge/3
		for start < erste && !utf8.RuneStart(text[start]) {
			start++
		}
		if i := strings.IndexByte(text[start:erste], ' '); i >= 0 {
			start += i + 1
		}
	}
	ende := min(len(text), start+laenge)
	for ende < len(text) && !utf8.RuneStart(text[ende]) {
		ende++
	}
	stueck := text[start:ende]
	var aus []Stueck
	dazu := func(s string, t bool) {
		if s != "" {
			aus = append(aus, Stueck{s, t})
		}
	}
	if start > 0 {
		dazu("… ", false)
	}
	zuletzt := 0
	if erste >= 0 {
		zerlege(stueck, func(w string, von, bis int) bool {
			if len(w) <= maxWort*2 && passt(Falten(w)) {
				dazu(stueck[zuletzt:von], false)
				dazu(stueck[von:bis], true)
				zuletzt = bis
			}
			return true
		})
	}
	dazu(stueck[zuletzt:], false)
	return aus
}
