package suche

import (
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Feld ist eine Menge von Teilen einer Mail.
type Feld uint8

const (
	Text Feld = 1 << iota
	Betreff
	Von
	An
	Datei
	alleFelder = Text | Betreff | Von | An | Datei
)

// Marke ist eine Menge von Zuständen einer Mail.
type Marke uint8

const (
	Gelesen Marke = 1 << iota
	Markiert
	Beantwortet
	MitAnhang
	Entwurf
	weg // gelöscht oder nie dagewesen
)

// Art bestimmt, wie ein Wort gesucht wird.
type Art uint8

const (
	Anfang     Art = iota // rech findet Rechnung
	Genau                 // =rechnung
	Mittendrin            // *nummer* findet Rechnungsnummer
	Unscharf              // rechnugn~ findet Rechnung
	Folge                 // "offene rechnung"
)

// Wort ist ein Suchbegriff. Mehrere Worte stehen direkt hintereinander.
type Wort struct {
	Worte []string
	Feld  Feld
	Art   Art
}

// Klausel ist erfüllt, wenn eine der Alternativen passt.
type Klausel struct {
	Nicht        bool
	Alternativen []Wort
}

// Anfrage ist eine fertige Suche: alle Klauseln und alle Filter müssen passen.
type Anfrage struct {
	Klauseln []Klausel
	// Filter; Nullwerte schränken nicht ein.
	Muss, DarfNicht Marke
	Seit, Vor       int64 // Unixzeit, Vor ausschließlich
	MinGroesse      int64
	Nur             uint32 // nur diese Mail, für Regeln
	Konten, Ordner  map[uint32]bool
	OhneOrdner      map[uint32]bool
	// Namen aus in: und konto:, der Aufrufer löst sie in Nummern auf.
	OrdnerNamen, KontoNamen, OhneOrdnerNamen []string
	Fehler                                   []string

	NachRelevanz bool
	// Doppelte zeigt auch gleiche Mails aus mehreren Ordnern.
	Doppelte   bool
	Ab, Anzahl int
}

type stueck struct {
	schluessel, wert string
	nicht, zitat     bool
}

// stuecke teilt die Eingabe an Leerzeichen, Anführungszeichen halten zusammen.
func stuecke(s string) []stueck {
	var aus []stueck
	r := []rune(strings.NewReplacer("„", `"`, "“", `"`, "”", `"`).Replace(s))
	for i := 0; i < len(r); {
		if unicode.IsSpace(r[i]) {
			i++
			continue
		}
		var t stueck
		if r[i] == '-' && i+1 < len(r) && !unicode.IsSpace(r[i+1]) {
			t.nicht = true
			i++
		}
		var b strings.Builder
		for i < len(r) && !unicode.IsSpace(r[i]) {
			if r[i] == ':' && t.schluessel == "" && !t.zitat && bekannt[strings.ToLower(b.String())] != "" {
				t.schluessel = bekannt[strings.ToLower(b.String())]
				b.Reset()
				i++
				continue
			}
			if r[i] == '"' {
				t.zitat = true
				i++
				for i < len(r) && r[i] != '"' {
					b.WriteRune(r[i])
					i++
				}
				i++
				break
			}
			b.WriteRune(r[i])
			i++
		}
		t.wert = b.String()
		aus = append(aus, t)
	}
	return aus
}

var bekannt = map[string]string{
	"von": "von", "from": "von", "an": "an", "to": "an", "cc": "an", "betreff": "betreff", "subject": "betreff",
	"text": "text", "body": "text", "datei": "datei", "anhang": "datei", "filename": "datei",
	"hat": "hat", "has": "hat", "ist": "ist", "is": "ist", "in": "in", "ordner": "in", "konto": "konto",
	"vor": "vor", "before": "vor", "nach": "nach", "after": "nach", "seit": "nach", "am": "am", "on": "am", "datum": "am",
	"groesser": "groesser", "größer": "groesser", "larger": "groesser", "sortiert": "sortiert",
}

var felder = map[string]Feld{"von": Von, "an": An, "betreff": Betreff, "text": Text, "datei": Datei}

// Lies versteht die Suchzeile, siehe README. jetzt ist der Bezug für
// „heute“, „gestern“ und „7t“.
func Lies(s string, jetzt time.Time) Anfrage {
	var a Anfrage
	oder := false
	for _, t := range stuecke(s) {
		if t.schluessel == "" && !t.zitat && !t.nicht && (t.wert == "ODER" || t.wert == "OR" || t.wert == "|") {
			oder = len(a.Klauseln) > 0
			continue
		}
		wert := strings.ToLower(strings.TrimSpace(t.wert))
		marke := func(m Marke, an bool) {
			if an != t.nicht {
				a.Muss |= m
			} else {
				a.DarfNicht |= m
			}
		}
		switch t.schluessel {
		case "", "von", "an", "betreff", "text", "datei":
			f := alleFelder
			if t.schluessel != "" {
				f = felder[t.schluessel]
			}
			if w, ok := liesWort(t, f); ok {
				if oder && !t.nicht && !a.Klauseln[len(a.Klauseln)-1].Nicht {
					k := &a.Klauseln[len(a.Klauseln)-1]
					k.Alternativen = append(k.Alternativen, w)
				} else {
					a.Klauseln = append(a.Klauseln, Klausel{Nicht: t.nicht, Alternativen: []Wort{w}})
				}
			}
		case "hat":
			switch wert {
			case "anhang", "anhänge", "attachment", "datei":
				marke(MitAnhang, true)
			case "stern", "star":
				marke(Markiert, true)
			default:
				a.Fehler = append(a.Fehler, "hat:"+t.wert+" gibt es nicht")
			}
		case "ist":
			switch wert {
			case "ungelesen", "neu", "unread":
				marke(Gelesen, false)
			case "gelesen", "read":
				marke(Gelesen, true)
			case "markiert", "wichtig", "starred", "flagged":
				marke(Markiert, true)
			case "beantwortet", "answered":
				marke(Beantwortet, true)
			case "entwurf", "draft":
				marke(Entwurf, true)
			default:
				a.Fehler = append(a.Fehler, "ist:"+t.wert+" gibt es nicht")
			}
		case "in":
			if t.nicht {
				a.OhneOrdnerNamen = append(a.OhneOrdnerNamen, t.wert)
			} else {
				a.OrdnerNamen = append(a.OrdnerNamen, t.wert)
			}
		case "konto":
			a.KontoNamen = append(a.KontoNamen, t.wert)
		case "vor", "nach", "am":
			von, bis, ok := zeitraum(wert, jetzt)
			if !ok {
				a.Fehler = append(a.Fehler, "Datum „"+t.wert+"“ nicht verstanden")
				continue
			}
			if t.schluessel != "vor" {
				a.Seit = max(a.Seit, von.Unix())
			}
			if t.schluessel == "vor" && (a.Vor == 0 || von.Unix() < a.Vor) {
				a.Vor = von.Unix()
			}
			if t.schluessel == "am" && (a.Vor == 0 || bis.Unix() < a.Vor) {
				a.Vor = bis.Unix()
			}
		case "groesser":
			n, ok := groesse(wert)
			if !ok {
				a.Fehler = append(a.Fehler, "Größe „"+t.wert+"“ nicht verstanden")
				continue
			}
			a.MinGroesse = n
		case "sortiert":
			a.NachRelevanz = strings.HasPrefix(wert, "rel")
		}
		oder = false
	}
	return a
}

func liesWort(t stueck, f Feld) (Wort, bool) {
	w := Wort{Feld: f}
	roh := t.wert
	switch {
	case t.zitat:
		w.Art = Folge
	case strings.HasPrefix(roh, "="):
		w.Art = Genau
	case strings.HasPrefix(roh, "*") && len(roh) > 1:
		w.Art = Mittendrin
	case strings.HasSuffix(roh, "~") || strings.HasPrefix(roh, "~"):
		w.Art = Unscharf
	}
	w.Worte = Worte(roh)
	if len(w.Worte) == 0 {
		return w, false
	}
	if w.Art == Folge && len(w.Worte) == 1 {
		w.Art = Genau
	}
	// 219,00 oder ada@example.de: mehrere Wörter, die zusammengehören.
	// Bei der Suche ab Wortanfang darf das letzte noch unvollständig sein.
	if len(w.Worte) > 1 && w.Art != Folge && w.Art != Anfang {
		w.Art = Folge
	}
	return w, true
}

// zeitraum versteht 2026-09-14, 14.09.2026, 2026-09, 09.2026, 2026, heute,
// gestern und Abstände wie 7t, 3w, 6m, 1j. Bis ist ausschließlich.
func zeitraum(s string, jetzt time.Time) (von, bis time.Time, ok bool) {
	ort := jetzt.Location()
	heute := time.Date(jetzt.Year(), jetzt.Month(), jetzt.Day(), 0, 0, 0, 0, ort)
	switch s {
	case "heute", "today":
		return heute, heute.AddDate(0, 0, 1), true
	case "gestern", "yesterday":
		return heute.AddDate(0, 0, -1), heute, true
	}
	for _, f := range []struct {
		form           string
		jahr, mon, tag int
	}{{"2006-01-02", 0, 0, 1}, {"2.1.2006", 0, 0, 1}, {"2.1.06", 0, 0, 1}, {"2006-01", 0, 1, 0}, {"1.2006", 0, 1, 0}, {"2006", 1, 0, 0}} {
		if t, err := time.ParseInLocation(f.form, s, ort); err == nil {
			return t, t.AddDate(f.jahr, f.mon, f.tag), true
		}
	}
	if len(s) > 1 {
		if n, err := strconv.Atoi(s[:len(s)-1]); err == nil && n >= 0 && n < 100000 {
			morgen := heute.AddDate(0, 0, 1)
			switch s[len(s)-1] {
			case 't', 'd':
				return heute.AddDate(0, 0, -n), morgen, true
			case 'w':
				return heute.AddDate(0, 0, -7*n), morgen, true
			case 'm':
				return heute.AddDate(0, -n, 0), morgen, true
			case 'j', 'y':
				return heute.AddDate(-n, 0, 0), morgen, true
			}
		}
	}
	return von, bis, false
}

func groesse(s string) (int64, bool) {
	s = strings.TrimSuffix(s, "b")
	mal := int64(1)
	switch {
	case strings.HasSuffix(s, "k"):
		mal, s = 1<<10, s[:len(s)-1]
	case strings.HasSuffix(s, "m"):
		mal, s = 1<<20, s[:len(s)-1]
	}
	n, err := strconv.ParseInt(s, 10, 32)
	return n * mal, err == nil && n >= 0
}
