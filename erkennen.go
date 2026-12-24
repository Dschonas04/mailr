package main

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Datumsfund ist ein Datum, das im Text einer Mail steht.
type Datumsfund struct {
	Tag  string `json:"tag"`  // 2027-02-09
	Zeit string `json:"zeit"` // 14:30, leer: ganztägig
	Text string `json:"text"` // die Stelle in der Mail
	Ort  string `json:"ort,omitempty"`
}

var monate = map[string]time.Month{}

func init() {
	for i, n := range []string{"januar jan january", "februar feb february", "märz mär mrz march mar", "april apr", "mai may", "juni jun june", "juli jul july",
		"august aug", "september sep sept", "oktober okt october oct", "november nov", "dezember dez december dec"} {
		for w := range strings.FieldsSeq(n) {
			monate[w] = time.Month(i + 1)
		}
	}
}

const (
	monatRE = `(januar|january|jan|februar|february|feb|märz|mär|mrz|march|mar|april|apr|mai|may|juni|june|jun|juli|july|jul|august|aug|september|sept|sep|oktober|october|okt|oct|november|nov|dezember|december|dez|dec)`
	tageRE  = `(montag|dienstag|mittwoch|donnerstag|freitag|samstag|sonnabend|sonntag|monday|tuesday|wednesday|thursday|friday|saturday|sunday)`
)

var (
	datumWort     = regexp.MustCompile(`(?i)(?:^|[^\d.,])(\d{1,2})(?:\.|st|nd|rd|th)?\s*` + monatRE + `\b\.?(?:\s+(\d{4})\b)?`)
	datumEnglisch = regexp.MustCompile(`(?i)\b` + monatRE + `\s+(\d{1,2})(?:st|nd|rd|th)?\b(?:,?\s+(\d{4})\b)?`)
	datumZahl     = regexp.MustCompile(`(?:^|[^\d.,])(\d{1,2})\.(\d{1,2})\.(\d{4}|\d{2})?(?:[^\d]|$)`)
	datumISO      = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
	datumRelativ  = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(übermorgen|morgen|heute|tomorrow|today)(?:[^\p{L}]|$)`)
	datumWochentg = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:am|nächsten|kommenden|diesen|on|next|this)\s+` + tageRE + `\b`)
	uhrzeit       = regexp.MustCompile(`(?i)(?:^|[^\d.,:-])([01]?\d|2[0-3])(?:[:.]([0-5]\d))?\s*(?:uhr\b|h\b|o'clock)|(?:^|[^\d.,:-])([01]?\d|2[0-3]):([0-5]\d)(?:[^\d:]|$)`)
	raum          = regexp.MustCompile(`(?:^|\s)((?:Raum|Saal|Hörsaal|Zimmer|Room)\s+[\p{L}\d][\p{L}\d./-]*)`)
	zitatkopf     = regexp.MustCompile(`(?i)^(am|on) .+(schrieb|wrote).*:\s*$|^-{2,} ?$|^-{4,}`)
)

var wochentage = map[string]time.Weekday{"montag": 1, "dienstag": 2, "mittwoch": 3, "donnerstag": 4, "freitag": 5, "samstag": 6, "sonnabend": 6, "sonntag": 0,
	"monday": 1, "tuesday": 2, "wednesday": 3, "thursday": 4, "friday": 5, "saturday": 6, "sunday": 0}

// erkenneTermin sucht das erste Datum nach dem Tag der Mail. Zitate und
// Signaturen zählen nicht.
func erkenneTermin(text string, mail time.Time) *Datumsfund {
	if len(text) > 20000 {
		text = strings.ToValidUTF8(text[:20000], "")
	}
	heute := time.Date(mail.Year(), mail.Month(), mail.Day(), 0, 0, 0, 0, time.UTC)
	for z := range strings.SplitSeq(text, "\n") {
		z = strings.TrimSpace(z)
		if zitatkopf.MatchString(z) {
			return nil
		}
		if z == "" || z[0] == '>' {
			continue
		}
		tag, von, bis := datumIn(z, heute)
		if tag.IsZero() {
			continue
		}
		relativ := datumRelativ.MatchString(z[von:bis])
		v := &Datumsfund{Tag: tag.Format(time.DateOnly), Text: strings.Trim(z[von:bis], " .,;:()")}
		// Die Uhrzeit steht meist dahinter, sonst irgendwo in der Zeile.
		m, ab := uhrzeit.FindStringSubmatchIndex(z[bis:]), bis
		if m == nil {
			m, ab = uhrzeit.FindStringSubmatchIndex(z[:von]), 0
		}
		if m != nil {
			teil := func(i int) string {
				if m[2*i] < 0 {
					return ""
				}
				return z[ab+m[2*i] : ab+m[2*i+1]]
			}
			std, min := teil(1)+teil(3), teil(2)+teil(4)
			if min == "" {
				min = "00"
			}
			if len(std) == 1 {
				std = "0" + std
			}
			v.Zeit = std + ":" + min
		}
		if relativ && v.Zeit == "" { // „Sie haben heute gewonnen“ ist kein Termin
			continue
		}
		if r := raum.FindStringSubmatch(z); r != nil {
			v.Ort = strings.TrimRight(r[1], ".-/")
		}
		return v
	}
	return nil
}

func datumIn(z string, heute time.Time) (tag time.Time, von, bis int) {
	von = len(z)
	nimm := func(m []int, jahr string, monat time.Month, tagText string) {
		if m == nil || m[0] >= von {
			return
		}
		t, _ := strconv.Atoi(tagText)
		j, _ := strconv.Atoi(jahr)
		fest := jahr != ""
		if !fest {
			j = heute.Year()
		} else if j < 100 {
			j += 2000
		}
		d := time.Date(j, monat, t, 0, 0, 0, 0, time.UTC)
		if d.Day() != t || d.Month() != monat { // 31. Februar
			return
		}
		if d.Before(heute) && !fest {
			// Nur der Jahreswechsel: „12. Januar“ im Dezember. Ein Datum von
			// letzter Woche ist keines vom nächsten Jahr.
			if d = d.AddDate(1, 0, 0); d.Sub(heute) > 200*24*time.Hour {
				return
			}
		}
		if d.Before(heute) || d.Sub(heute) > 3*366*24*time.Hour {
			return
		}
		tag, von, bis = d, m[0], m[1]
	}
	teil := func(m []int, i int) string {
		if m == nil || m[2*i] < 0 {
			return ""
		}
		return z[m[2*i]:m[2*i+1]]
	}
	m := datumWort.FindStringSubmatchIndex(z)
	nimm(m, teil(m, 3), monate[strings.ToLower(teil(m, 2))], teil(m, 1))
	m = datumEnglisch.FindStringSubmatchIndex(z)
	nimm(m, teil(m, 3), monate[strings.ToLower(teil(m, 1))], teil(m, 2))
	m = datumZahl.FindStringSubmatchIndex(z)
	monat, _ := strconv.Atoi(teil(m, 2))
	nimm(m, teil(m, 3), time.Month(monat), teil(m, 1))
	m = datumISO.FindStringSubmatchIndex(z)
	monat, _ = strconv.Atoi(teil(m, 2))
	nimm(m, teil(m, 1), time.Month(monat), teil(m, 3))
	if m = datumRelativ.FindStringSubmatchIndex(z); m != nil && m[2] < von && !strings.HasSuffix(strings.ToLower(z[:m[2]]), "guten ") {
		n := map[string]int{"morgen": 1, "tomorrow": 1, "übermorgen": 2}[strings.ToLower(teil(m, 1))]
		tag, von, bis = heute.AddDate(0, 0, n), m[2], m[3]
	}
	if m = datumWochentg.FindStringSubmatchIndex(z); m != nil && m[2] < von {
		n := (int(wochentage[strings.ToLower(teil(m, 1))]) - int(heute.Weekday()) + 7) % 7
		if n == 0 {
			n = 7
		}
		tag, von, bis = heute.AddDate(0, 0, n), m[2], m[3]
	}
	return tag, von, bis
}

// ---------- Feiertage ----------

type Feiertag struct {
	Tag  string `json:"tag"`
	Name string `json:"name"`
}

// ostern nach Gauß in der Fassung von Lichtenberg.
func ostern(j int) time.Time {
	k := j / 100
	m := 15 + (3*k+3)/4 - (8*k+13)/25
	s := 2 - (3*k+3)/4
	a := j % 19
	d := (19*a + m) % 30
	r := (d + a/11) / 29
	og := 21 + d - r
	sz := 7 - (j+j/4+s)%7
	return time.Date(j, 3, og+7-(og-sz)%7, 0, 0, 0, 0, time.UTC)
}

// feiertage sind die Feiertage, die in ganz Deutschland gelten.
func feiertage(j int) []Feiertag {
	o := ostern(j)
	fest := func(m time.Month, t int) time.Time { return time.Date(j, m, t, 0, 0, 0, 0, time.UTC) }
	aus := []Feiertag{}
	for _, f := range []struct {
		t time.Time
		n string
	}{{fest(1, 1), "Neujahr"}, {o.AddDate(0, 0, -2), "Karfreitag"}, {o.AddDate(0, 0, 1), "Ostermontag"}, {fest(5, 1), "Tag der Arbeit"},
		{o.AddDate(0, 0, 39), "Christi Himmelfahrt"}, {o.AddDate(0, 0, 50), "Pfingstmontag"}, {fest(10, 3), "Tag der Deutschen Einheit"},
		{fest(12, 25), "1. Weihnachtstag"}, {fest(12, 26), "2. Weihnachtstag"}} {
		aus = append(aus, Feiertag{f.t.Format(time.DateOnly), f.n})
	}
	return aus
}
