package suche

import (
	"encoding/binary"
	"sort"
)

// blockGroesse: so viele Mails teilen sich einen Eintrag im Superindex.
const blockGroesse = 128

// sprung ist ein Eintrag im Superindex einer Trefferliste. Er nennt die letzte
// Mail des Blocks und wo der Block liegt. Beim Schneiden zweier Listen wird
// nur hier gesucht, übersprungene Blöcke werden nie entpackt.
type sprung struct {
	letzte uint32 // letzte Mail im Block
	vor    uint32 // letzte Mail davor, Bezug für den ersten Abstand
	daten  uint32 // Beginn in liste.daten
	pos    uint32 // Beginn in liste.pos
	felder Feld   // in welchen Feldern das Wort in diesem Block vorkommt
}

// liste hält zu einem Wort alle Mails, aufsteigend und als Abstände gepackt.
// daten: Abstand, Felder, Anzahl. pos: die Stellen, nur für Wortfolgen gelesen.
type liste struct {
	super  []sprung
	daten  []byte
	pos    []byte
	anzahl uint32
}

func (l *liste) letzte() uint32 {
	if len(l.super) == 0 {
		return 0
	}
	return l.super[len(l.super)-1].letzte
}

// anfuegen hängt eine Mail an. dok muss größer sein als alle bisherigen.
func (l *liste) anfuegen(dok uint32, felder Feld, stellen []uint32) {
	vor := l.letzte()
	if l.anzahl%blockGroesse == 0 {
		l.super = append(l.super, sprung{vor: vor, daten: uint32(len(l.daten)), pos: uint32(len(l.pos))})
	}
	l.daten = binary.AppendUvarint(l.daten, uint64(dok-vor))
	l.daten = append(l.daten, byte(felder))
	l.daten = binary.AppendUvarint(l.daten, uint64(len(stellen)))
	var p uint32
	for _, s := range stellen {
		l.pos = binary.AppendUvarint(l.pos, uint64(s-p))
		p = s
	}
	s := &l.super[len(l.super)-1]
	s.letzte = dok
	s.felder |= felder
	l.anzahl++
}

// lauf wandert durch eine Liste.
type lauf struct {
	l      *liste
	block  int
	rest   int // noch nicht gelesene Einträge im Block
	off    int
	posOff int // Stellen des aktuellen Eintrags
	dok    uint32
	felder Feld
	tf     uint32
	ende   bool
	folgen bool // Stellen mitführen, nur für Wortfolgen nötig
	feld   Feld // Blöcke ohne diese Felder überspringen
}

func (l *liste) lauf(feld Feld, folgen bool) lauf {
	r := lauf{l: l, block: -1, feld: feld, folgen: folgen}
	r.weiter()
	return r
}

func (r *lauf) oeffne(b int) {
	for b < len(r.l.super) && r.l.super[b].felder&r.feld == 0 {
		b++
	}
	if b >= len(r.l.super) {
		r.ende = true
		return
	}
	s := r.l.super[b]
	r.block, r.off, r.posOff, r.dok, r.tf = b, int(s.daten), int(s.pos), s.vor, 0
	r.rest = blockGroesse
	if b == len(r.l.super)-1 {
		r.rest = int(r.l.anzahl) - b*blockGroesse
	}
}

func uvarint(b []byte, off int) (uint32, int) {
	x := uint32(b[off])
	off++
	if x < 0x80 {
		return x, off
	}
	x &= 0x7f
	for schub := 7; ; schub += 7 {
		c := b[off]
		off++
		x |= uint32(c&0x7f) << schub
		if c < 0x80 {
			return x, off
		}
	}
}

// weiter geht zum nächsten Eintrag.
func (r *lauf) weiter() {
	if r.rest == 0 {
		r.oeffne(r.block + 1)
		if r.ende {
			return
		}
	}
	// Stellen des alten Eintrags überspringen
	if r.folgen {
		for i := uint32(0); i < r.tf; i++ {
			for r.l.pos[r.posOff] >= 0x80 {
				r.posOff++
			}
			r.posOff++
		}
	}
	var d uint32
	d, r.off = uvarint(r.l.daten, r.off)
	r.dok += d
	r.felder = Feld(r.l.daten[r.off])
	r.tf, r.off = uvarint(r.l.daten, r.off+1)
	r.rest--
}

// bis geht zum ersten Eintrag >= ziel und springt dabei über den Superindex.
func (r *lauf) bis(ziel uint32) {
	if r.ende || r.dok >= ziel {
		return
	}
	s := r.l.super
	if s[r.block].letzte < ziel {
		// Erst in wachsenden Schritten, dann halbierend: nahe Ziele kosten wenig.
		lo, schritt := r.block+1, 1
		hi := lo
		for hi < len(s) && s[hi].letzte < ziel {
			lo = hi + 1
			hi += schritt
			schritt *= 2
		}
		hi = min(hi, len(s))
		b := lo + sort.Search(hi-lo, func(i int) bool { return s[lo+i].letzte >= ziel })
		r.oeffne(b)
		if r.ende {
			return
		}
		r.weiter()
	}
	for !r.ende && r.dok < ziel {
		r.weiter()
	}
}

// stellen liest die Stellen des aktuellen Eintrags.
func (r *lauf) stellen(aus []uint32) []uint32 {
	aus = aus[:0]
	off, p := r.posOff, uint32(0)
	for i := uint32(0); i < r.tf; i++ {
		var d uint32
		d, off = uvarint(r.l.pos, off)
		p += d
		aus = append(aus, p)
	}
	return aus
}
