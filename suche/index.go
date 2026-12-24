// Package suche ist die Suchmaschine von Mailr: ein umgekehrter Index im
// Arbeitsspeicher mit zwei Superindizes. Der eine liegt über dem Wörterbuch
// (jedes 64. Wort) und findet Wortanfänge, der andere über jeder Trefferliste
// (jeder 128. Eintrag) und überspringt beim Schneiden ganze Blöcke.
package suche

import (
	"cmp"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	fachGroesse  = 64      // Wörter je Eintrag im Superindex des Wörterbuchs
	neuGrenze    = 4096    // so viele neue Wörter warten auf das Einsortieren
	feldAbstand  = 1 << 20 // Stelle = Feldnummer * feldAbstand + laufende Nummer
	maxJeFeld    = 50000   // Wörter je Feld
	jahrSekunden = 365 * 24 * 3600
)

// Attribut ist, was außer dem Text für Filter und Reihenfolge zählt.
type Attribut struct {
	Datum         int64
	Konto, Ordner uint32
	Groesse       uint32
	Marken        Marke
	// Gruppe ist gleich bei Kopien derselben Mail in mehreren Ordnern, 0 = keine.
	Gruppe uint64
}

// Dok ist eine Mail für den Index. ID muss mit jeder neuen Mail wachsen.
type Dok struct {
	ID uint32
	Attribut
	Text, Betreff, Von, An, Datei string
}

type eintrag struct {
	datum         int64
	konto, ordner uint32
	groesse       uint32
	vertreter     uint32 // kleinste ID der Gruppe
	worte         uint32
	marken        Marke
}

// Index ist für gleichzeitige Nutzung sicher.
type Index struct {
	mu        sync.RWMutex
	begriffe  map[string]uint32
	namen     []string
	listen    []liste
	sortiert  []uint32 // Wortnummern nach Alphabet
	ober      []string // Superindex: jedes 64. Wort aus sortiert
	neu       []uint32 // noch nicht einsortiert
	drei      map[uint32][]uint32
	eintraege []eintrag
	gruppen   map[uint64]uint32
	lebend    int
	worte     uint64
	puffer    sync.Pool
}

// Neu legt einen leeren Index an.
func Neu() *Index {
	return &Index{begriffe: map[string]uint32{}, drei: map[uint32][]uint32{}, gruppen: map[uint64]uint32{},
		eintraege: []eintrag{{marken: weg}}}
}

// Stand beschreibt den Umfang des Index.
type Stand struct {
	Mails   int `json:"mails"`
	Woerter int `json:"woerter"`
	Bytes   int `json:"bytes"`
}

func (x *Index) Stand() Stand {
	x.mu.RLock()
	defer x.mu.RUnlock()
	s := Stand{Mails: x.lebend, Woerter: len(x.namen)}
	for i := range x.listen {
		l := &x.listen[i]
		s.Bytes += len(l.daten) + len(l.pos) + 20*len(l.super)
	}
	return s
}

// Letzte ist die höchste bisher vergebene ID.
func (x *Index) Letzte() uint32 {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return uint32(len(x.eintraege) - 1)
}

// Dazu nimmt eine Mail auf. Eine schon bekannte oder zu kleine ID wird
// abgelehnt: die Listen sind nach ID sortiert.
func (x *Index) Dazu(d Dok) bool {
	stellen := map[string][]uint32{}
	felderVon := map[string]Feld{}
	var anzahl uint32
	for nr, s := range [5]string{d.Text, d.Betreff, d.Von, d.An, d.Datei} {
		ws := Worte(s)
		if len(ws) > maxJeFeld {
			ws = ws[:maxJeFeld]
		}
		for i, w := range ws {
			stellen[w] = append(stellen[w], uint32(nr*feldAbstand+i))
			felderVon[w] |= 1 << nr
		}
		anzahl += uint32(len(ws))
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	if d.ID < uint32(len(x.eintraege)) {
		return false
	}
	for uint32(len(x.eintraege)) < d.ID {
		x.eintraege = append(x.eintraege, eintrag{marken: weg})
	}
	x.eintraege = append(x.eintraege, eintrag{worte: anzahl, marken: weg})
	x.setze(d.ID, d.Attribut)
	x.worte += uint64(anzahl)
	for w, st := range stellen {
		nr, ok := x.begriffe[w]
		if !ok {
			w = strings.Clone(w) // sonst hielte das Wort den ganzen Mailtext fest
			nr = uint32(len(x.namen))
			x.begriffe[w] = nr
			x.namen = append(x.namen, w)
			x.listen = append(x.listen, liste{})
			x.neu = append(x.neu, nr)
			x.dreierDazu(w, nr)
		}
		x.listen[nr].anfuegen(d.ID, felderVon[w], st)
	}
	if len(x.neu) > neuGrenze {
		x.einsortieren()
	}
	return true
}

func (x *Index) setze(id uint32, a Attribut) {
	e := &x.eintraege[id]
	if e.marken&weg != 0 && a.Marken&weg == 0 {
		x.lebend++
	}
	e.datum, e.konto, e.ordner, e.groesse, e.marken = a.Datum, a.Konto, a.Ordner, a.Groesse, a.Marken
	e.vertreter = id
	if a.Gruppe != 0 {
		if v, ok := x.gruppen[a.Gruppe]; ok {
			e.vertreter = v
		} else {
			x.gruppen[a.Gruppe] = id
		}
	}
}

// Setze ersetzt die Attribute einer Mail, etwa nach Verschieben oder Lesen.
func (x *Index) Setze(id uint32, a Attribut) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if id > 0 && id < uint32(len(x.eintraege)) {
		x.setze(id, a)
	}
}

// Weg nimmt eine Mail aus den Ergebnissen.
func (x *Index) Weg(id uint32) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if id < uint32(len(x.eintraege)) && x.eintraege[id].marken&weg == 0 {
		x.eintraege[id].marken |= weg
		x.lebend--
	}
}

// NurDiese gleicht mit der Datenbank ab: alles, was fehlt, gilt als gelöscht.
func (x *Index) NurDiese(alle map[uint32]Attribut) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.lebend, x.gruppen = 0, map[uint64]uint32{}
	for id := range x.eintraege {
		x.eintraege[id].marken = weg
		if a, ok := alle[uint32(id)]; ok && id > 0 {
			x.setze(uint32(id), a)
		}
	}
}

// ---------- Wörterbuch ----------

func (x *Index) einsortieren() {
	nachName := func(a, b uint32) int { return strings.Compare(x.namen[a], x.namen[b]) }
	slices.SortFunc(x.neu, nachName)
	zusammen := make([]uint32, 0, len(x.sortiert)+len(x.neu))
	i, j := 0, 0
	for i < len(x.sortiert) && j < len(x.neu) {
		if nachName(x.sortiert[i], x.neu[j]) < 0 {
			zusammen = append(zusammen, x.sortiert[i])
			i++
		} else {
			zusammen = append(zusammen, x.neu[j])
			j++
		}
	}
	zusammen = append(append(zusammen, x.sortiert[i:]...), x.neu[j:]...)
	x.sortiert, x.neu = zusammen, nil
	x.ober = x.ober[:0]
	for i := 0; i < len(zusammen); i += fachGroesse {
		x.ober = append(x.ober, x.namen[zusammen[i]])
	}
}

// mitAnfang liefert alle Wortnummern mit diesem Anfang.
func (x *Index) mitAnfang(a string) []uint32 {
	var aus []uint32
	fach := max(0, sort.SearchStrings(x.ober, a)-1)
	i := fach * fachGroesse
	for i < len(x.sortiert) && x.namen[x.sortiert[i]] < a {
		i++
	}
	for ; i < len(x.sortiert) && strings.HasPrefix(x.namen[x.sortiert[i]], a); i++ {
		aus = append(aus, x.sortiert[i])
	}
	for _, nr := range x.neu {
		if strings.HasPrefix(x.namen[nr], a) {
			aus = append(aus, nr)
		}
	}
	return aus
}

// dreier ruft f für jede Folge von drei Bytes auf, mit $ als Rand.
func dreier(w string, rand bool, f func(uint32)) {
	if rand {
		w = "$" + w + "$"
	}
	for i := 0; i+3 <= len(w); i++ {
		f(uint32(w[i])<<16 | uint32(w[i+1])<<8 | uint32(w[i+2]))
	}
}

func (x *Index) dreierDazu(w string, nr uint32) {
	dreier(w, true, func(d uint32) {
		l := x.drei[d]
		if len(l) == 0 || l[len(l)-1] != nr {
			x.drei[d] = append(l, nr)
		}
	})
}

func (x *Index) mitTeil(t string) []uint32 {
	if len(t) < 3 {
		return x.mitAnfang(t)
	}
	var kurz []uint32
	erste, fehlt := true, false
	dreier(t, false, func(d uint32) {
		l := x.drei[d]
		fehlt = fehlt || len(l) == 0
		if erste || len(l) < len(kurz) {
			kurz, erste = l, false
		}
	})
	if fehlt {
		return nil
	}
	var aus []uint32
	for _, nr := range kurz {
		if strings.Contains(x.namen[nr], t) {
			aus = append(aus, nr)
		}
	}
	return aus
}

func tippfehler(w string) int {
	switch {
	case len(w) < 4:
		return 0
	case len(w) < 8:
		return 1
	}
	return 2
}

func (x *Index) aehnlich(w string) []uint32 {
	g := tippfehler(w)
	zahl := make([]uint8, len(x.namen))
	var gesehen []uint32
	n := 0
	dreier(w, true, func(d uint32) {
		n++
		for _, nr := range x.drei[d] {
			if zahl[nr] == 0 {
				gesehen = append(gesehen, nr)
			}
			if zahl[nr] < 255 {
				zahl[nr]++
			}
		}
	})
	// Ein Tippfehler zerstört höchstens drei Dreier, ein Dreher vier.
	noetig := max(1, n-4*g)
	var aus []uint32
	for _, nr := range gesehen {
		if int(zahl[nr]) >= noetig && abstand(w, x.namen[nr], g) <= g {
			aus = append(aus, nr)
		}
	}
	return aus
}

// ---------- Suche ----------

// Ergebnis einer Suche. IDs ist die angeforderte Seite, Gesamt alle Treffer.
type Ergebnis struct {
	IDs      []uint32
	Gesamt   int
	Hinweise []string
	Dauer    time.Duration
	passt    []func(string) bool
}

// Passt sagt, ob ein gefaltetes Wort hervorgehoben werden soll. Ohne
// Suchwörter ist der Rückgabewert nil.
func (e Ergebnis) Passt() func(string) bool {
	if len(e.passt) == 0 {
		return nil
	}
	return func(w string) bool {
		for _, f := range e.passt {
			if f(w) {
				return true
			}
		}
		return false
	}
}

// quelle ist eine Trefferliste mit ihrem Gewicht.
type quelle struct {
	l       *liste
	gewicht float32
}

// ast ist ein aufgelöstes Wort: je Glied der Folge die passenden Listen.
type ast struct {
	glieder [][]quelle
	feld    Feld
	kosten  int
}

type menge struct {
	doks   []uint32
	punkte []float32
}

// arbeit ist wiederverwendeter Platz zum Vereinigen von Listen.
type arbeit struct {
	da     []uint64 // ein Bit je Mail
	grob   []uint64 // ein Bit je Wort in da, zum Überspringen leerer Bereiche
	punkte []float32
	werten bool
}

func (x *Index) hole() *arbeit {
	a, _ := x.puffer.Get().(*arbeit)
	if a == nil {
		a = &arbeit{}
	}
	if n := len(x.eintraege); len(a.punkte) < n {
		n += n / 4
		a.punkte = make([]float32, n)
		a.da = make([]uint64, n/64+1)
		a.grob = make([]uint64, n/4096+1)
	}
	return a
}

// punkt rechnet nur, wenn nach Relevanz sortiert wird.
func (a *arbeit) punkt(x *Index, r *lauf, gewicht float32) float32 {
	if !a.werten {
		return 0
	}
	return x.punkt(r, gewicht)
}

func (a *arbeit) dazu(dok uint32, p float32) {
	w, b := dok>>6, uint64(1)<<(dok&63)
	if a.da[w]&b == 0 {
		a.da[w] |= b
		a.grob[w>>6] |= 1 << (w & 63)
		a.punkte[dok] = p
	} else if p > a.punkte[dok] {
		a.punkte[dok] = p
	}
}

func (a *arbeit) hat(dok uint32) bool { return a.da[dok>>6]&(1<<(dok&63)) != 0 }

// ernte liest alles aufsteigend aus und leert den Platz.
func (a *arbeit) ernte() menge {
	var m menge
	n := 0
	for _, g := range a.grob {
		n += bits.OnesCount64(g)
	}
	m.doks = make([]uint32, 0, n*2)
	m.punkte = make([]float32, 0, n*2)
	for i, g := range a.grob {
		for ; g != 0; g &= g - 1 {
			w := i<<6 | bits.TrailingZeros64(g)
			for v := a.da[w]; v != 0; v &= v - 1 {
				d := uint32(w<<6 | bits.TrailingZeros64(v))
				m.doks = append(m.doks, d)
				m.punkte = append(m.punkte, a.punkte[d])
			}
			a.da[w] = 0
		}
		a.grob[i] = 0
	}
	return m
}

func (x *Index) quellen(nrn []uint32, voll string) []quelle {
	aus := make([]quelle, 0, len(nrn))
	for _, nr := range nrn {
		g := float32(math.Log(1 + float64(x.lebend+1)/float64(x.listen[nr].anzahl)))
		if x.namen[nr] != voll {
			g *= 0.6 // nur ähnlich oder länger als gesucht
		}
		aus = append(aus, quelle{&x.listen[nr], g})
	}
	return aus
}

// sichtbar sagt, ob eines der Wörter in einer Mail steht, die ok zulässt.
func (x *Index) sichtbar(nrn []uint32, ok func(uint32) bool) bool {
	for _, nr := range nrn {
		for r := x.listen[nr].lauf(alleFelder, false); !r.ende; r.weiter() {
			if ok(r.dok) {
				return true
			}
		}
	}
	return false
}

func (x *Index) nurSichtbar(nrn []uint32, ok func(uint32) bool) []uint32 {
	return slices.DeleteFunc(slices.Clone(nrn), func(nr uint32) bool { return !x.sichtbar([]uint32{nr}, ok) })
}

// loese schlägt ein Wort im Wörterbuch nach.
func (x *Index) loese(w Wort, e *Ergebnis, nicht bool, ok func(uint32) bool) ast {
	a := ast{feld: w.Feld}
	for i, wort := range w.Worte {
		var nrn []uint32
		letztes := i == len(w.Worte)-1
		passt := func(s string) bool { return s == wort }
		art := w.Art
		if art == Folge || !letztes {
			art = Genau
		}
		switch art {
		case Genau:
			if nr, ok := x.begriffe[wort]; ok {
				nrn = []uint32{nr}
			}
		case Anfang:
			passt = func(s string) bool { return strings.HasPrefix(s, wort) }
			nrn = x.mitAnfang(wort)
			// Nichts da: großzügiger suchen und es dazusagen. Dabei zählen nur
			// Wörter aus Mails, die diese Suche sehen darf: der Index ist für alle
			// Postfächer derselbe, ein Hinweis darf nichts aus fremden verraten.
			if len(w.Worte) == 1 && !nicht && len(wort) >= 3 && !x.sichtbar(nrn, ok) {
				if nrn = x.nurSichtbar(x.mitTeil(wort), ok); len(nrn) > 0 {
					passt = func(s string) bool { return strings.Contains(s, wort) }
					e.Hinweise = append(e.Hinweise, "„"+wort+"“ kommt nur innerhalb von Wörtern vor")
				} else if nrn = x.nurSichtbar(x.aehnlich(wort), ok); len(nrn) > 0 {
					passt = func(s string) bool { return abstand(wort, s, tippfehler(wort)) <= tippfehler(wort) }
					beste := slices.MinFunc(nrn, func(a, b uint32) int {
						return cmp.Or(abstand(wort, x.namen[a], maxWort)-abstand(wort, x.namen[b], maxWort), strings.Compare(x.namen[a], x.namen[b]))
					})
					e.Hinweise = append(e.Hinweise, "„"+wort+"“ kommt nicht vor, gesucht wurde nach Ähnlichem wie „"+x.namen[beste]+"“")
				}
			}
		case Mittendrin:
			passt = func(s string) bool { return strings.Contains(s, wort) }
			nrn = x.mitTeil(wort)
		case Unscharf:
			passt = func(s string) bool { return abstand(wort, s, tippfehler(wort)) <= tippfehler(wort) }
			nrn = x.aehnlich(wort)
		}
		if !nicht {
			e.passt = append(e.passt, passt)
		}
		q := x.quellen(nrn, wort)
		k := 0
		for _, s := range q {
			k += int(s.l.anzahl)
		}
		if i == 0 || k < a.kosten {
			a.kosten = k
		}
		a.glieder = append(a.glieder, q)
	}
	return a
}

func (x *Index) punkt(r *lauf, gewicht float32) float32 {
	var f float32 = 1
	switch {
	case r.felder&Betreff != 0:
		f = 3
	case r.felder&Von != 0:
		f = 2.5
	case r.felder&(An|Datei) != 0:
		f = 1.5
	}
	schnitt := float32(x.worte)/float32(len(x.eintraege)) + 1
	tf := float32(r.tf)
	return gewicht * f * tf / (tf + 0.6 + 0.6*float32(x.eintraege[r.dok].worte)/schnitt)
}

// vereine sammelt alle Mails aus den Listen, die der Filter durchlässt.
func (x *Index) vereine(q []quelle, feld Feld, ok func(uint32) bool, a *arbeit) menge {
	for _, s := range q {
		for r := s.l.lauf(feld, false); !r.ende; r.weiter() {
			if r.felder&feld == 0 || !a.werten && a.hat(r.dok) {
				continue
			}
			if ok(r.dok) {
				a.dazu(r.dok, a.punkt(x, &r, s.gewicht))
			}
		}
	}
	return a.ernte()
}

// schnitt lässt von kand übrig, was in einer der Listen steht. Beide Seiten
// springen: die Liste über ihren Superindex, die Kandidaten halbierend.
func (x *Index) schnitt(kand menge, q []quelle, feld Feld, a *arbeit) menge {
	for _, s := range q {
		r := s.l.lauf(feld, false)
		for i := 0; !r.ende && i < len(kand.doks); {
			r.bis(kand.doks[i])
			if r.ende {
				break
			}
			if r.dok == kand.doks[i] {
				if r.felder&feld != 0 {
					a.dazu(r.dok, a.punkt(x, &r, s.gewicht))
				}
				i++
				continue
			}
			if i++; i < len(kand.doks) && kand.doks[i] < r.dok {
				j, _ := slices.BinarySearch(kand.doks[i:], r.dok)
				i += j
			}
		}
	}
	return a.ernte()
}

// folge prüft, ob die Glieder direkt hintereinander stehen.
func (x *Index) folge(kand menge, glieder [][]quelle, feld Feld) menge {
	enden := make([][]uint32, len(kand.doks))
	var st []uint32
	for g, q := range glieder {
		naechste := make([][]uint32, len(kand.doks))
		for _, s := range q {
			r := s.l.lauf(feld, true)
			for i, d := range kand.doks {
				if g > 0 && len(enden[i]) == 0 {
					continue
				}
				if r.bis(d); r.ende {
					break
				}
				if r.dok != d {
					continue
				}
				st = r.stellen(st)
				for _, p := range st {
					if Feld(1)<<(p/feldAbstand)&feld == 0 {
						continue
					}
					if g == 0 || slices.Contains(enden[i], p-1) {
						naechste[i] = append(naechste[i], p)
					}
				}
			}
		}
		enden = naechste
	}
	var aus menge
	for i, d := range kand.doks {
		if len(enden[i]) > 0 {
			aus.doks = append(aus.doks, d)
			aus.punkte = append(aus.punkte, kand.punkte[i]*1.5)
		}
	}
	return aus
}

// werteAus liefert die Mails zu einem Ast, bei kand != nil nur aus kand.
func (x *Index) werteAus(t ast, kand *menge, ok func(uint32) bool, a *arbeit) menge {
	reihe := slices.Clone(t.glieder)
	kosten := func(q []quelle) (n int) {
		for _, s := range q {
			n += int(s.l.anzahl)
		}
		return
	}
	slices.SortStableFunc(reihe, func(a, b []quelle) int { return kosten(a) - kosten(b) })
	var m menge
	if kand == nil {
		m = x.vereine(reihe[0], t.feld, ok, a)
	} else {
		m = x.schnitt(*kand, reihe[0], t.feld, a)
	}
	for _, q := range reihe[1:] {
		m = x.schnitt(m, q, t.feld, a)
	}
	if len(t.glieder) > 1 {
		m = x.folge(m, t.glieder, t.feld)
	}
	return m
}

func (x *Index) klausel(aeste []ast, kand *menge, ok func(uint32) bool, a *arbeit) menge {
	if len(aeste) == 1 {
		return x.werteAus(aeste[0], kand, ok, a)
	}
	teile := make([]menge, len(aeste))
	for i, t := range aeste {
		teile[i] = x.werteAus(t, kand, ok, a)
	}
	for _, m := range teile {
		for i, d := range m.doks {
			a.dazu(d, m.punkte[i])
		}
	}
	return a.ernte()
}

func (x *Index) filter(q *Anfrage) func(uint32) bool {
	nicht := q.DarfNicht | weg
	return func(d uint32) bool {
		e := &x.eintraege[d]
		return e.marken&nicht == 0 && e.marken&q.Muss == q.Muss &&
			e.datum >= q.Seit && (q.Vor == 0 || e.datum < q.Vor) &&
			(q.Ordner == nil || q.Ordner[e.ordner]) && (q.Konten == nil || q.Konten[e.konto]) &&
			(len(q.OhneOrdner) == 0 || !q.OhneOrdner[e.ordner]) &&
			int64(e.groesse) >= q.MinGroesse && (q.Nur == 0 || d == q.Nur)
	}
}

// Suche führt eine Anfrage aus. Ein Seit von 0 lässt auch Mails ohne Datum zu.
func (x *Index) Suche(q Anfrage) Ergebnis {
	beginn := time.Now()
	x.mu.RLock()
	defer x.mu.RUnlock()
	var e Ergebnis
	if q.Seit == 0 {
		q.Seit = math.MinInt64
	}
	ok := x.filter(&q)
	// Für die Hilfe bei Tippfehlern zählt nur, wem die Mails gehören, nicht der
	// gerade gewählte Ordner oder Zeitraum.
	darf := func(d uint32) bool {
		e := &x.eintraege[d]
		return e.marken&weg == 0 && (q.Konten == nil || q.Konten[e.konto])
	}
	type aufgeloest struct {
		aeste  []ast
		kosten int
	}
	var muss, nicht []aufgeloest
	for _, k := range q.Klauseln {
		var g aufgeloest
		for _, w := range k.Alternativen {
			if len(w.Worte) == 0 {
				continue
			}
			t := x.loese(w, &e, k.Nicht, darf)
			g.aeste, g.kosten = append(g.aeste, t), g.kosten+t.kosten
		}
		if len(g.aeste) == 0 {
			continue
		}
		if k.Nicht {
			nicht = append(nicht, g)
		} else {
			muss = append(muss, g)
		}
	}
	a := x.hole()
	defer x.puffer.Put(a)
	a.werten = q.NachRelevanz
	// Das seltenste Wort zuerst, dann bleibt für die häufigen wenig zu prüfen.
	slices.SortStableFunc(muss, func(a, b aufgeloest) int { return a.kosten - b.kosten })
	var m menge
	if len(muss) == 0 {
		for d := 1; d < len(x.eintraege); d++ {
			if ok(uint32(d)) {
				m.doks = append(m.doks, uint32(d))
			}
		}
		m.punkte = make([]float32, len(m.doks))
	} else {
		m = x.klausel(muss[0].aeste, nil, ok, a)
		for _, g := range muss[1:] {
			if len(m.doks) == 0 {
				break
			}
			n := x.klausel(g.aeste, &m, ok, a)
			// Punkte zusammenzählen: n ist eine Teilmenge von m
			j := 0
			for i, d := range n.doks {
				for m.doks[j] != d {
					j++
				}
				n.punkte[i] += m.punkte[j]
			}
			m = n
		}
	}
	for _, g := range nicht {
		raus := x.klausel(g.aeste, &m, ok, a)
		j, n := 0, 0
		for i, d := range m.doks {
			for j < len(raus.doks) && raus.doks[j] < d {
				j++
			}
			if j < len(raus.doks) && raus.doks[j] == d {
				continue
			}
			m.doks[n], m.punkte[n] = d, m.punkte[i]
			n++
		}
		m.doks, m.punkte = m.doks[:n], m.punkte[:n]
	}
	x.auswahl(m, &q, &e, a)
	e.Dauer = time.Since(beginn)
	return e
}

type rang struct {
	wert float64
	dok  uint32
}

func (a rang) vor(b rang) bool { return a.wert > b.wert || (a.wert == b.wert && a.dok > b.dok) }

// auswahl zählt, lässt Kopien weg und sucht die besten Ab+Anzahl Mails mit
// einem Haufen heraus, statt alle zu sortieren.
func (x *Index) auswahl(m menge, q *Anfrage, e *Ergebnis, a *arbeit) {
	k := q.Ab + q.Anzahl
	jetzt := time.Now().Unix()
	haufen := make([]rang, 0, min(k, len(m.doks))+1)
	for i, d := range m.doks {
		s := &x.eintraege[d]
		if !q.Doppelte {
			w, b := s.vertreter>>6, uint64(1)<<(s.vertreter&63)
			if a.da[w]&b != 0 {
				continue
			}
			a.da[w] |= b
		}
		e.Gesamt++
		if k == 0 {
			continue
		}
		r := rang{float64(s.datum), d}
		if q.NachRelevanz && len(q.Klauseln) > 0 {
			alter := math.Max(0, float64(jetzt-s.datum)) / jahrSekunden
			r.wert = float64(m.punkte[i]) * (0.6 + 0.4*math.Exp(-alter))
		}
		if len(haufen) == k {
			if !r.vor(haufen[0]) {
				continue
			}
			haufen[0] = r
			for i := 0; ; { // oben steht der schlechteste
				kind := 2*i + 1
				if kind >= k {
					break
				}
				if kind+1 < k && haufen[kind].vor(haufen[kind+1]) {
					kind++
				}
				if !haufen[i].vor(haufen[kind]) {
					break
				}
				haufen[i], haufen[kind] = haufen[kind], haufen[i]
				i = kind
			}
			continue
		}
		haufen = append(haufen, r)
		for i := len(haufen) - 1; i > 0; {
			eltern := (i - 1) / 2
			if !haufen[eltern].vor(haufen[i]) {
				break
			}
			haufen[i], haufen[eltern] = haufen[eltern], haufen[i]
			i = eltern
		}
	}
	if !q.Doppelte {
		for _, d := range m.doks {
			a.da[x.eintraege[d].vertreter>>6] = 0
		}
	}
	slices.SortFunc(haufen, func(a, b rang) int {
		if a.vor(b) {
			return -1
		}
		return 1
	})
	e.IDs = make([]uint32, 0, max(0, len(haufen)-q.Ab))
	for i := q.Ab; i < len(haufen); i++ {
		e.IDs = append(e.IDs, haufen[i].dok)
	}
}
