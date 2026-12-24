package main

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Zahlen ist die Auswertung der eigenen Post für die Seite „In Zahlen“.
type Zahlen struct {
	Jahr       int     `json:"jahr"` // 0: alles
	Jahre      []int   `json:"jahre"`
	Empfangen  int     `json:"empfangen"`
	Gesendet   int     `json:"gesendet"`
	Ungelesen  int     `json:"ungelesen"`
	Groesse    int64   `json:"groesse"`
	Stunden    [24]int `json:"stunden"`
	Tage       [7]int  `json:"tage"` // Montag zuerst
	Absender   []Platz `json:"absender"`
	Empfaenger []Platz `json:"empfaenger"`
	// Gespraech ist das längste, Rekord der Tag mit der meisten Post.
	Gespraech       string `json:"gespraech"`
	GespraechLaenge int    `json:"gespraechLaenge"`
	Rekord          string `json:"rekord"`
	RekordMails     int    `json:"rekordMails"`
}

type Platz struct {
	Name    string `json:"name"`
	Adresse string `json:"adresse"`
	Anzahl  int    `json:"anzahl"`
}

// rangliste sind die n häufigsten, bei Gleichstand nach Adresse.
func rangliste(m map[string]*Platz, n int) []Platz {
	aus := make([]Platz, 0, len(m))
	for _, p := range m {
		aus = append(aus, *p)
	}
	slices.SortFunc(aus, func(a, b Platz) int {
		return cmp.Or(cmp.Compare(b.Anzahl, a.Anzahl), cmp.Compare(a.Adresse, b.Adresse))
	})
	return aus[:min(n, len(aus))]
}

func zaehle(m map[string]*Platz, wer string) {
	adr := adresse(wer)
	if adr == "" {
		return
	}
	p := m[adr]
	if p == nil {
		p = &Platz{Name: anzeigename(wer), Adresse: adr}
		m[adr] = p
	}
	p.Anzahl++
}

// zahlen wertet die Mails eines Besitzers aus, ohne Spam und Papierkorb. Eine
// Mail, die in mehreren Ordnern liegt, zählt einmal.
func (a *App) zahlen(besitzer string, jahr int) (Zahlen, error) {
	aus := Zahlen{Jahr: jahr, Jahre: []int{}}
	konten, err := a.sp.konten("besitzer=?", besitzer)
	if err != nil {
		return aus, err
	}
	eigen := map[string]bool{}
	for _, k := range konten {
		l, err := k.absender()
		if err != nil {
			return aus, err
		}
		for _, x := range l {
			eigen[strings.ToLower(x.Address)] = true
		}
	}
	z, err := a.sp.db.Query(`SELECT MIN(m.datum), MIN(m.marken&1), MAX(m.groesse), m.strang, m.betreff, m.von, m.an
		FROM mails m JOIN konten k ON k.id=m.konto JOIN ordner o ON o.id=m.ordner
		WHERE k.besitzer=? AND o.rolle NOT IN ('spam','papierkorb','entwuerfe') GROUP BY m.gruppe`, besitzer)
	if err != nil {
		return aus, err
	}
	defer z.Close()
	type strang struct {
		betreff string
		datum   int64
		n       int
	}
	jahre, tage := map[int]bool{}, map[string]int{}
	straenge := map[int64]*strang{}
	absender, empfaenger := map[string]*Platz{}, map[string]*Platz{}
	for z.Next() {
		var datum, groesse, s int64
		var gelesen int
		var betreff, von, an string
		if err := z.Scan(&datum, &gelesen, &groesse, &s, &betreff, &von, &an); err != nil {
			return aus, err
		}
		t := time.Unix(datum, 0)
		jahre[t.Year()] = true
		if jahr != 0 && t.Year() != jahr {
			continue
		}
		aus.Groesse += groesse
		if g := straenge[s]; g == nil {
			straenge[s] = &strang{betreff, datum, 1}
		} else {
			if g.n++; datum < g.datum { // benannt nach der ersten Mail
				g.betreff, g.datum = betreff, datum
			}
		}
		if eigen[adresse(von)] {
			aus.Gesendet++
			l, _ := leseAdressen(an)
			for _, x := range l {
				zaehle(empfaenger, x.String())
			}
			continue
		}
		aus.Empfangen++
		if gelesen == 0 {
			aus.Ungelesen++
		}
		aus.Stunden[t.Hour()]++
		aus.Tage[(int(t.Weekday())+6)%7]++
		tage[t.Format(time.DateOnly)]++
		zaehle(absender, von)
	}
	if err := z.Err(); err != nil {
		return aus, err
	}
	for j := range jahre {
		aus.Jahre = append(aus.Jahre, j)
	}
	slices.SortFunc(aus.Jahre, func(a, b int) int { return b - a })
	for _, g := range straenge {
		if g.n > max(1, aus.GespraechLaenge) || g.n > 1 && g.n == aus.GespraechLaenge && g.betreff < aus.Gespraech {
			aus.Gespraech, aus.GespraechLaenge = g.betreff, g.n
		}
	}
	for t, n := range tage {
		if n > aus.RekordMails || n == aus.RekordMails && t < aus.Rekord {
			aus.Rekord, aus.RekordMails = t, n
		}
	}
	aus.Absender, aus.Empfaenger = rangliste(absender, 8), rangliste(empfaenger, 8)
	return aus, nil
}

func (a *App) apiZahlen(w http.ResponseWriter, r *http.Request, b string) {
	z, err := a.zahlen(b, int(min(zahl32(r.URL.Query().Get("jahr")), 9999)))
	gib(w, z, err)
}
