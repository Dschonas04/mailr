package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Windows bringt keine Zeitzonen mit

	"github.com/teambition/rrule-go"
)

const (
	maxICS         = 2 << 20
	maxICSTermine  = 2000
	maxVorkommen   = 1000 // je Termin und Abfrage
	maxSchritte    = 20000
	maxAusnahmen   = 5000 // EXDATE je Datei
	maxJeMail      = 200
	maxGezeigt     = 5   // Termine, die eine geöffnete Mail zeigt
	maxReihenJe    = 20  // unbeantwortete Reihen je Absender
	maxReihen      = 200 // unbeantwortete Reihen aus Mails, mehr nimmt der Kalender nicht an
	maxGaeste      = 200
	maxTerminTexte = 20000
)

type Teilnehmer struct {
	Name    string `json:"name"`
	Adresse string `json:"adresse"`
	Stand   string `json:"stand,omitempty"` // ja, vielleicht, nein oder leer
}

// Termin ist ein Eintrag im Kalender. Ganztägige Termine liegen auf
// Mitternacht UTC, das Ende ist immer der erste Augenblick danach.
type Termin struct {
	ID  uint32 `json:"id"`
	UID string `json:"uid"`
	// RID ist gesetzt, wenn der Eintrag ein einzelnes Vorkommen einer Reihe
	// ersetzt: dessen ursprünglicher Beginn.
	RID         int64        `json:"rid,omitempty"`
	Folge       int          `json:"folge"`
	Stempel     int64        `json:"stempel"`
	Titel       string       `json:"titel"`
	Ort         string       `json:"ort"`
	Notiz       string       `json:"notiz"`
	Beginn      int64        `json:"beginn"`
	Ende        int64        `json:"ende"`
	Ganztags    bool         `json:"ganztags"`
	Zone        string       `json:"zone"`
	Regel       string       `json:"regel,omitempty"`
	Ausser      []int64      `json:"ausser,omitempty"`
	Abgesagt    bool         `json:"abgesagt,omitempty"`
	Organisator Teilnehmer   `json:"organisator"`
	Gaeste      []Teilnehmer `json:"gaeste,omitempty"`
	Antwort     string       `json:"antwort,omitempty"`
	Quelle      string       `json:"quelle"`             // selbst, mail oder import
	Einladung   bool         `json:"einladung"`          // der Organisator erwartet eine Antwort
	Konto       uint32       `json:"konto,omitempty"`    // Postfach, über das er kam oder verschickt wird
	Von         string       `json:"von,omitempty"`      // wer die Mail geschickt hat
	Mail        string       `json:"mail,omitempty"`     // Message-ID dazu
	Absender    string       `json:"absender,omitempty"` // eigene Adresse, von der eingeladen wird

	// Geheim: stammt aus einer verschlüsselten Mail. Antworten gehen nur
	// verschlüsselt hinaus, KI-Zugang und Abo zeigen nur, dass da etwas ist.
	Geheim bool `json:"geheim,omitempty"`

	reiheAb int64 // bei einem Vorkommen: Beginn der ganzen Reihe
}

// verhuellt lässt von einem geheimen Termin nur die Zeit übrig.
func (t Termin) verhuellt() Termin {
	if t.Geheim {
		t.Titel, t.Ort, t.Notiz, t.Organisator, t.Gaeste = "Beschäftigt", "", "", Teilnehmer{}, nil
	}
	return t
}

// Kalender ist der Inhalt einer ICS-Datei.
type Kalender struct {
	Methode string
	Termine []Termin
}

type icsZeile struct {
	name, wert string
	param      map[string]string
}

// icsZeilen setzt umbrochene Zeilen zusammen und zerlegt sie.
func icsZeilen(s string) []icsZeile {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\n ", ""), "\n\t", "")
	var aus []icsZeile
	for z := range strings.SplitSeq(s, "\n") {
		// Der Doppelpunkt vor dem Wert, nicht der in einem Parameter
		quote, trenner, teile := false, -1, []int{}
		for i := 0; i < len(z) && trenner < 0; i++ {
			switch z[i] {
			case '"':
				quote = !quote
			case ';':
				if !quote {
					teile = append(teile, i)
				}
			case ':':
				if !quote {
					trenner = i
				}
			}
		}
		if trenner < 1 {
			continue
		}
		teile = append(teile, trenner)
		k := icsZeile{name: strings.ToUpper(strings.TrimSpace(z[:teile[0]])), wert: z[trenner+1:], param: map[string]string{}}
		for i := 1; i < len(teile); i++ {
			name, wert, _ := strings.Cut(z[teile[i-1]+1:teile[i]], "=")
			k.param[strings.ToUpper(name)] = strings.Trim(wert, `"`)
		}
		aus = append(aus, k)
	}
	return aus
}

var icsKlar = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";")

func icsText(s string) string {
	return kuerze(strings.TrimSpace(gueltig(icsKlar.Replace(s))), maxTerminTexte)
}

// windowsZonen: Outlook und Exchange nennen Zeitzonen nach Windows.
var windowsZonen = map[string]string{
	"W. Europe Standard Time": "Europe/Berlin", "Central Europe Standard Time": "Europe/Budapest", "Central European Standard Time": "Europe/Warsaw",
	"Romance Standard Time": "Europe/Paris", "GMT Standard Time": "Europe/London", "Greenwich Standard Time": "Atlantic/Reykjavik",
	"E. Europe Standard Time": "Europe/Chisinau", "FLE Standard Time": "Europe/Kiev", "GTB Standard Time": "Europe/Bucharest",
	"Russian Standard Time": "Europe/Moscow", "Turkey Standard Time": "Europe/Istanbul", "Israel Standard Time": "Asia/Jerusalem",
	"Egypt Standard Time": "Africa/Cairo", "South Africa Standard Time": "Africa/Johannesburg", "Morocco Standard Time": "Africa/Casablanca",
	"Eastern Standard Time": "America/New_York", "Central Standard Time": "America/Chicago", "Mountain Standard Time": "America/Denver",
	"US Mountain Standard Time": "America/Phoenix", "Pacific Standard Time": "America/Los_Angeles", "Alaskan Standard Time": "America/Anchorage",
	"Hawaiian Standard Time": "Pacific/Honolulu", "Atlantic Standard Time": "America/Halifax", "E. South America Standard Time": "America/Sao_Paulo",
	"Argentina Standard Time": "America/Buenos_Aires", "Arabian Standard Time": "Asia/Dubai", "Arab Standard Time": "Asia/Riyadh",
	"Iran Standard Time": "Asia/Tehran", "Pakistan Standard Time": "Asia/Karachi", "India Standard Time": "Asia/Kolkata",
	"SE Asia Standard Time": "Asia/Bangkok", "Singapore Standard Time": "Asia/Singapore", "China Standard Time": "Asia/Shanghai",
	"Taipei Standard Time": "Asia/Taipei", "Tokyo Standard Time": "Asia/Tokyo", "Korea Standard Time": "Asia/Seoul",
	"W. Australia Standard Time": "Australia/Perth", "E. Australia Standard Time": "Australia/Brisbane", "AUS Eastern Standard Time": "Australia/Sydney",
	"New Zealand Standard Time": "Pacific/Auckland", "UTC": "UTC", "Coordinated Universal Time": "UTC",
}

func ladeZone(name string) (*time.Location, bool) {
	name = strings.TrimSpace(name)
	if w, ok := windowsZonen[name]; ok {
		name = w
	}
	if name == "" || name == "Local" {
		return nil, false
	}
	// Manche schreiben /freeassociation.sourceforge.net/Europe/Berlin
	teile := strings.Split(strings.Trim(name, "/"), "/")
	for i := range teile {
		if l, err := time.LoadLocation(strings.Join(teile[i:], "/")); err == nil {
			return l, true
		}
	}
	return nil, false
}

type umstellung struct {
	ab     time.Time // Ortszeit, als UTC geführt
	regel  string
	sekund int
}

// zonen liest die VTIMEZONE-Blöcke, für Namen, die niemand kennt.
func zonen(z []icsZeile) map[string][]umstellung {
	aus := map[string][]umstellung{}
	name := ""
	var u umstellung
	for _, k := range z {
		switch {
		case k.name == "BEGIN" && k.wert == "VTIMEZONE":
			name = ""
		case k.name == "TZID":
			name = k.wert
		case k.name == "BEGIN" && (k.wert == "STANDARD" || k.wert == "DAYLIGHT"):
			u = umstellung{}
		case k.name == "BEGIN" && k.wert == "VEVENT":
			return aus
		case k.name == "DTSTART":
			u.ab, _ = time.Parse("20060102T150405", k.wert)
		case k.name == "RRULE":
			u.regel = k.wert
		case k.name == "TZOFFSETTO":
			if v := strings.TrimLeft(k.wert, "+-"); len(v) >= 4 {
				h, _ := strconv.Atoi(v[:2])
				m, _ := strconv.Atoi(v[2:4])
				if u.sekund = h*3600 + m*60; k.wert[0] == '-' {
					u.sekund = -u.sekund
				}
			}
		case k.name == "END" && (k.wert == "STANDARD" || k.wert == "DAYLIGHT") && len(aus[name]) < 10 && len(aus) < 10:
			aus[name] = append(aus[name], u)
		}
	}
	return aus
}

// rolleAus rechnet die Regeln einer Zone einmal aus, für 1970 bis 2100. Sie
// wiederholen sich jährlich, Outlook beginnt sie im Jahr 1601.
func rolleAus(l []umstellung) []umstellung {
	var aus []umstellung
	leer := false
	for _, u := range l {
		aus = append(aus, umstellung{ab: u.ab, sekund: u.sekund})
		if !strings.HasPrefix(u.regel, "FREQ=YEARLY") || leer || strings.Contains(u.regel, "COUNT") || strings.Contains(u.regel, "INTERVAL") {
			continue
		}
		ab := u.ab
		if ab.Year() < 1970 {
			ab = time.Date(1970, ab.Month(), min(ab.Day(), 28), ab.Hour(), ab.Minute(), 0, 0, time.UTC)
		}
		if !trifft(u.regel, ab) {
			leer = true
			continue
		}
		for _, x := range vorkommen(u.regel, ab, ab, time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)) {
			aus = append(aus, umstellung{ab: x, sekund: u.sekund})
		}
	}
	slices.SortStableFunc(aus, func(a, b umstellung) int { return a.ab.Compare(b.ab) })
	return aus
}

// abstand ist der Abstand zu UTC, der zur Ortszeit t gilt.
func abstand(l []umstellung, t time.Time) (int, bool) {
	i := sort.Search(len(l), func(i int) bool { return l[i].ab.After(t) })
	if i == 0 {
		return 0, false
	}
	return l[i-1].sekund, true
}

// icsZeit liest DTSTART und Verwandte. Zeiten ohne Zone gelten am Ort des Servers.
func icsZeit(k icsZeile, fremd map[string][]umstellung) (t time.Time, tag bool, err error) {
	w := strings.TrimSpace(k.wert)
	if len(w) == 8 {
		t, err = time.Parse("20060102", w)
		return t, true, err
	}
	if strings.HasSuffix(w, "Z") {
		t, err = time.Parse("20060102T150405Z", w)
		return t, false, err
	}
	ort := time.Local
	if name := k.param["TZID"]; name != "" {
		if l, ok := ladeZone(name); ok {
			ort = l
		} else if roh, err := time.Parse("20060102T150405", w); err == nil {
			if s, ok := abstand(fremd[name], roh); ok {
				ort = time.FixedZone("", s)
			}
		}
	}
	t, err = time.ParseInLocation("20060102T150405", w, ort)
	return t, false, err
}

var icsDauer = regexp.MustCompile(`^\+?P(?:(\d{1,4})W)?(?:(\d{1,5})D)?(?:T(?:(\d{1,5})H)?(?:(\d{1,6})M)?(?:(\d{1,7})S)?)?$`)

func icsPerson(k icsZeile) Teilnehmer {
	w := strings.TrimSpace(k.wert)
	if len(w) > 7 && strings.EqualFold(w[:7], "mailto:") {
		w = w[7:]
	}
	if e := k.param["EMAIL"]; !strings.Contains(w, "@") && e != "" {
		w = e
	}
	t := Teilnehmer{Name: kuerze(gueltig(k.param["CN"]), 200), Adresse: strings.ToLower(kuerze(gueltig(w), 300))}
	switch strings.ToUpper(k.param["PARTSTAT"]) {
	case "ACCEPTED":
		t.Stand = "ja"
	case "TENTATIVE":
		t.Stand = "vielleicht"
	case "DECLINED":
		t.Stand = "nein"
	}
	return t
}

var fruehester = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)

// liesICS liest eine Kalenderdatei. Unlesbare Termine fallen einzeln weg.
func liesICS(s string) (Kalender, error) {
	var kal Kalender
	if len(s) > maxICS {
		return kal, errors.New("Die Kalenderdatei ist zu groß")
	}
	zeilen := icsZeilen(gueltig(s))
	fremd := zonen(zeilen)
	for name, l := range fremd {
		fremd[name] = rolleAus(l)
	}
	da, tiefe := false, 0
	var t Termin
	var ende, dauer icsZeile
	var ohneBeginn bool
	ausnahmen, leere := 0, 0
	for _, k := range zeilen {
		oben := strings.ToUpper(strings.TrimSpace(k.wert))
		if k.name == "BEGIN" {
			if oben == "VCALENDAR" {
				da = true
			}
			if oben == "VEVENT" && tiefe == 0 {
				t, ende, dauer, ohneBeginn, tiefe = Termin{}, icsZeile{}, icsZeile{}, true, 1
			} else if tiefe > 0 {
				tiefe++ // VALARM im Termin
			}
			continue
		}
		if k.name == "END" {
			if tiefe > 1 {
				tiefe--
				continue
			}
			if tiefe == 0 || oben != "VEVENT" {
				continue
			}
			tiefe = 0
			if t.UID == "" || len(kal.Termine) >= maxICSTermine || ohneBeginn && t.RID == 0 && kal.Methode != "CANCEL" {
				continue
			}
			beginn := time.Unix(t.Beginn, 0)
			t.Ende = t.Beginn
			if t.Ganztags {
				t.Ende += 86400
			}
			if ende.name != "" {
				if e, _, err := icsZeit(ende, fremd); err == nil && e.After(beginn) {
					t.Ende = e.Unix()
				}
			} else if m := icsDauer.FindStringSubmatch(strings.TrimSpace(dauer.wert)); m != nil {
				var n [5]int64
				for i := range n {
					n[i], _ = strconv.ParseInt(m[i+1], 10, 64)
				}
				if d := n[0]*604800 + n[1]*86400 + n[2]*3600 + n[3]*60 + n[4]; d > 0 {
					t.Ende = t.Beginn + d
				}
			}
			if t.Regel != "" && (leere >= 3 || !trifft(t.Regel, beginn.In(t.ort()))) {
				t.Regel = ""
				leere++
			}
			kal.Termine = append(kal.Termine, t)
			continue
		}
		if tiefe == 0 {
			if k.name == "METHOD" {
				kal.Methode = oben
			}
			continue
		}
		if tiefe > 1 {
			continue
		}
		switch k.name {
		case "UID":
			t.UID = kuerze(strings.TrimSpace(k.wert), 500)
		case "SUMMARY":
			t.Titel = kuerze(strings.Join(strings.Fields(icsText(k.wert)), " "), 500)
		case "LOCATION":
			t.Ort = kuerze(icsText(k.wert), 1000)
		case "DESCRIPTION":
			t.Notiz = icsText(k.wert)
		case "SEQUENCE":
			t.Folge, _ = strconv.Atoi(oben)
		case "X-MAILR-GEHEIM": // zählt nur beim Einlesen einer Datei, siehe uebernimm
			t.Geheim = oben == "1"
		case "STATUS":
			t.Abgesagt = oben == "CANCELLED"
		case "RRULE":
			t.Regel = oben
		case "ORGANIZER":
			t.Organisator = icsPerson(k)
			t.Organisator.Stand = ""
		case "ATTENDEE":
			if len(t.Gaeste) < maxGaeste {
				t.Gaeste = append(t.Gaeste, icsPerson(k))
			}
		case "DTEND":
			ende = k
		case "DURATION":
			dauer = k
		case "DTSTAMP":
			if z, _, err := icsZeit(k, fremd); err == nil {
				t.Stempel = z.Unix()
			}
		case "DTSTART":
			if z, tag, err := icsZeit(k, fremd); err == nil && z.After(fruehester) {
				t.Beginn, t.Ganztags, ohneBeginn = z.Unix(), tag, false
				if n := z.Location().String(); !tag && n != "" && n != "Local" {
					t.Zone = n
				}
			}
		case "RECURRENCE-ID":
			if z, _, err := icsZeit(k, fremd); err == nil {
				t.RID = z.Unix()
			}
		case "EXDATE":
			for w := range strings.SplitSeq(k.wert, ",") {
				if ausnahmen >= maxAusnahmen {
					break
				}
				if z, _, err := icsZeit(icsZeile{wert: w, param: k.param}, fremd); err == nil && len(t.Ausser) < 1000 && ausnahmen < maxAusnahmen {
					ausnahmen++
					t.Ausser = append(t.Ausser, z.Unix())
				}
			}
		}
	}
	if !da {
		return kal, errors.New("Das ist keine Kalenderdatei")
	}
	return kal, nil
}

// ---------- Wiederholungen ----------

// ort ist die Zeitzone, in der sich der Termin wiederholt: 9 Uhr bleibt auch
// nach der Umstellung auf Sommerzeit 9 Uhr.
func (t Termin) ort() *time.Location {
	if t.Ganztags {
		return time.UTC
	}
	if l, ok := ladeZone(t.Zone); ok {
		return l
	}
	return time.Local
}

// liesRegel nimmt nur Regeln an, deren Berechnung kurz bleibt: sie kommen aus
// fremden Mails.
func liesRegel(s string, ort *time.Location) (*rrule.ROption, error) {
	if len(s) > 300 {
		return nil, errors.New("Die Wiederholung ist zu lang")
	}
	o, err := rrule.StrToROptionInLocation(s, ort)
	if err != nil {
		return nil, fmt.Errorf("Die Wiederholung ist ungültig: %w", err)
	}
	if o.Freq > rrule.DAILY || o.Interval < 0 || o.Interval > 1000 || o.Count < 0 || o.Count > 4000 {
		return nil, errors.New("Diese Wiederholung kann Mailr nicht")
	}
	o.Byhour, o.Byminute, o.Bysecond, o.Byeaster = nil, nil, nil, nil
	return o, nil
}

// trifft sagt, ob eine Regel gültig ist und überhaupt je zutrifft. Bei „am 30.
// Februar“ sucht die Bibliothek sonst bei jeder Anzeige bis ins Jahr 9999.
func trifft(regel string, beginn time.Time) bool {
	o, err := liesRegel(regel, beginn.Location())
	if err != nil {
		return false
	}
	o.Dtstart, o.Until, o.Count = beginn, time.Time{}, 0
	r, err := rrule.NewRRule(*o)
	if err != nil {
		return false
	}
	_, ok := r.Iterator()()
	return ok
}

// vorkommen sind die Anfänge einer Reihe von einschließlich von bis bis.
func vorkommen(regel string, beginn, von, bis time.Time) []time.Time {
	o, err := liesRegel(regel, beginn.Location())
	if err != nil {
		return nil
	}
	// Mit COUNT hilft kein Sprung, da muss von vorn gezählt werden. So alte
	// Reihen sind ohnehin zu Ende.
	if alt, ok := map[rrule.Frequency]int{rrule.DAILY: 11, rrule.WEEKLY: 40, rrule.MONTHLY: 40}[o.Freq]; ok && o.Count > 0 && beginn.AddDate(alt, 0, 0).Before(von) {
		return nil
	}
	if o.Freq == rrule.MONTHLY && o.Count == 0 && !(beginn.Month() == 2 && beginn.Day() == 29) {
		if n := (von.Year() - beginn.Year() - 1) / max(1, o.Interval); n > 0 {
			beginn = beginn.AddDate(n*max(1, o.Interval), 0, 0)
		}
	}
	// Tägliches und Wöchentliches springt gleich in die Nähe des Zeitraums, statt
	// von einem fernen Beginn an jeden Tag zu zählen.
	if o.Count == 0 && von.After(beginn) {
		if tage := map[rrule.Frequency]int{rrule.DAILY: 1, rrule.WEEKLY: 7}[o.Freq] * max(1, o.Interval); tage > 0 {
			if n := int(von.Sub(beginn).Hours()/24)/tage - 1; n > 0 {
				beginn = beginn.AddDate(0, 0, n*tage)
			}
		}
	}
	o.Dtstart = beginn
	// Ohne Ende suchte eine Regel ohne Treffer bis ins Jahr 9999.
	if o.Until.IsZero() || o.Until.After(bis) {
		o.Until = bis
	}
	if o.Until.Before(beginn) {
		return nil
	}
	r, err := rrule.NewRRule(*o)
	if err != nil {
		return nil
	}
	var aus []time.Time
	naechstes := r.Iterator()
	for range maxSchritte {
		t, ok := naechstes()
		if !ok || t.After(bis) || len(aus) >= maxVorkommen {
			break
		}
		if !t.Before(von) {
			aus = append(aus, t)
		}
	}
	return aus
}

// ---------- Schreiben ----------

var icsMaske = strings.NewReplacer(`\`, `\\`, "\r", "", "\n", `\n`, ",", `\,`, ";", `\;`)

type icsSchreiber struct{ b strings.Builder }

// zeile bricht nach 75 Bytes um, nie mitten in einem Zeichen.
func (s *icsSchreiber) zeile(z string) {
	n := 0
	for _, r := range z {
		l := len(string(r))
		if n+l > 74 {
			s.b.WriteString("\r\n ")
			n = 1
		}
		s.b.WriteRune(r)
		n += l
	}
	s.b.WriteString("\r\n")
}

func (s *icsSchreiber) zeit(name string, unix int64, t Termin) {
	z := time.Unix(unix, 0)
	switch {
	case t.Ganztags:
		s.zeile(name + ";VALUE=DATE:" + z.UTC().Format("20060102"))
	case t.Regel != "" || t.RID != 0:
		o := t.ort()
		if o == time.Local || o == time.UTC {
			s.zeile(name + ":" + z.UTC().Format("20060102T150405Z"))
			return
		}
		s.zeile(name + ";TZID=" + o.String() + ":" + z.In(o).Format("20060102T150405"))
	default:
		s.zeile(name + ":" + z.UTC().Format("20060102T150405Z"))
	}
}

func icsName(s string) string {
	return `"` + strings.NewReplacer(`"`, "'", "\r", "", "\n", " ").Replace(s) + `"`
}

func (s *icsSchreiber) person(art string, p Teilnehmer, mehr string) {
	if p.Adresse == "" || strings.ContainsAny(p.Adresse, "\r\n") {
		return
	}
	z := art
	if p.Name != "" {
		z += ";CN=" + icsName(p.Name)
	}
	s.zeile(z + mehr + ":mailto:" + p.Adresse)
}

var partstat = map[string]string{"ja": "ACCEPTED", "vielleicht": "TENTATIVE", "nein": "DECLINED", "": "NEEDS-ACTION"}

// zone beschreibt eine Zeitzone mit ihren Umstellungen für 15 Jahre.
func (s *icsSchreiber) zone(o *time.Location, ab time.Time) {
	s.zeile("BEGIN:VTIMEZONE")
	s.zeile("TZID:" + o.String())
	abst := func(n int) string {
		v := "+"
		if n < 0 {
			v, n = "-", -n
		}
		return fmt.Sprintf("%s%02d%02d", v, n/3600, n%3600/60)
	}
	t := ab.In(o)
	for range 30 {
		von, bis := t.ZoneBounds()
		_, nach := t.Zone()
		vor := nach
		if von.IsZero() {
			von = time.Date(1970, 1, 1, 0, 0, 0, 0, o)
		} else {
			_, vor = von.Add(-time.Second).Zone()
		}
		art := "STANDARD"
		if t.IsDST() {
			art = "DAYLIGHT"
		}
		s.zeile("BEGIN:" + art)
		s.zeile("DTSTART:" + von.UTC().Add(time.Duration(vor)*time.Second).Format("20060102T150405"))
		s.zeile("TZOFFSETFROM:" + abst(vor))
		s.zeile("TZOFFSETTO:" + abst(nach))
		s.zeile("END:" + art)
		if bis.IsZero() {
			break
		}
		t = bis
	}
	s.zeile("END:VTIMEZONE")
}

// schreibICS baut eine Kalenderdatei. methode ist PUBLISH, REQUEST, CANCEL oder REPLY.
func schreibICS(methode string, termine []Termin) string {
	s := &icsSchreiber{}
	s.zeile("BEGIN:VCALENDAR")
	s.zeile("VERSION:2.0")
	s.zeile("PRODID:-//Mailr//Kalender//DE")
	s.zeile("METHOD:" + methode)
	fertig := map[string]bool{}
	for _, t := range termine {
		o := t.ort()
		if (t.Regel != "" || t.RID != 0) && o != time.Local && o != time.UTC && !fertig[o.String()] {
			fertig[o.String()] = true
			s.zone(o, time.Unix(t.Beginn, 0))
		}
	}
	for _, t := range termine {
		s.zeile("BEGIN:VEVENT")
		s.zeile("UID:" + strings.NewReplacer("\r", "", "\n", "").Replace(t.UID))
		s.zeile("DTSTAMP:" + time.Now().UTC().Format("20060102T150405Z"))
		s.zeile("SEQUENCE:" + strconv.Itoa(t.Folge))
		s.zeit("DTSTART", t.Beginn, t)
		s.zeit("DTEND", t.Ende, t)
		if t.RID != 0 {
			s.zeit("RECURRENCE-ID", t.RID, t)
		}
		s.zeile("SUMMARY:" + icsMaske.Replace(t.Titel))
		if t.Ort != "" {
			s.zeile("LOCATION:" + icsMaske.Replace(t.Ort))
		}
		if t.Notiz != "" && methode != "REPLY" {
			s.zeile("DESCRIPTION:" + icsMaske.Replace(t.Notiz))
		}
		if t.Regel != "" {
			s.zeile("RRULE:" + strings.NewReplacer("\r", "", "\n", "").Replace(t.Regel))
		}
		for _, x := range t.Ausser {
			s.zeit("EXDATE", x, t)
		}
		if methode != "REPLY" {
			status := "CONFIRMED"
			if t.Abgesagt || methode == "CANCEL" {
				status = "CANCELLED"
			}
			s.zeile("STATUS:" + status)
		}
		if t.Geheim && methode == "PUBLISH" { // übersteht Herunterladen und Einlesen
			s.zeile("CLASS:CONFIDENTIAL")
			s.zeile("X-MAILR-GEHEIM:1")
		}
		s.person("ORGANIZER", t.Organisator, "")
		for _, g := range t.Gaeste {
			mehr := ";PARTSTAT=" + partstat[g.Stand]
			if methode == "REQUEST" {
				mehr += ";ROLE=REQ-PARTICIPANT;RSVP=TRUE"
			}
			s.person("ATTENDEE", g, mehr)
		}
		s.zeile("END:VEVENT")
	}
	s.zeile("END:VCALENDAR")
	return s.b.String()
}
