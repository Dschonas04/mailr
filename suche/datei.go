package suche

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
)

// Der Abzug hält Wörterbuch und Trefferlisten, damit der Start nicht jede Mail
// neu lesen muss. Die Attribute kommen immer frisch aus der Datenbank.
const kennung = "MAILR-INDEX-1\n"

// Speichere schreibt den Index in eine Datei, ganz oder gar nicht.
func (x *Index) Speichere(pfad string) error {
	x.mu.RLock()
	defer x.mu.RUnlock()
	neu := pfad + ".neu"
	f, err := os.OpenFile(neu, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(neu)
	defer f.Close()
	summe := crc32.NewIEEE()
	b := bufio.NewWriterSize(f, 1<<20)
	var z []byte
	schreibe := func(p []byte) {
		_, _ = summe.Write(p)
		_, _ = b.Write(p) // Fehler merkt sich bufio bis Flush
	}
	zahl := func(n uint64) {
		z = binary.AppendUvarint(z[:0], n)
		schreibe(z)
	}
	schreibe([]byte(kennung))
	zahl(uint64(len(x.eintraege)))
	for i := range x.eintraege {
		zahl(uint64(x.eintraege[i].worte))
	}
	zahl(uint64(len(x.namen)))
	for i, n := range x.namen {
		l := &x.listen[i]
		zahl(uint64(len(n)))
		schreibe([]byte(n))
		zahl(uint64(l.anzahl))
		for _, s := range l.super {
			zahl(uint64(s.letzte))
			zahl(uint64(s.daten))
			zahl(uint64(s.pos))
			zahl(uint64(s.felder))
		}
		zahl(uint64(len(l.daten)))
		schreibe(l.daten)
		zahl(uint64(len(l.pos)))
		schreibe(l.pos)
	}
	if err := b.Flush(); err != nil {
		return err
	}
	if _, err := f.Write(binary.BigEndian.AppendUint32(nil, summe.Sum32())); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return os.Rename(neu, pfad)
}

var errDatei = errors.New("suche: Indexdatei ist beschädigt oder aus einer anderen Version")

// Lade liest einen Abzug. Danach muss NurDiese die Attribute setzen.
func Lade(pfad string) (*Index, error) {
	b, err := os.ReadFile(pfad)
	if err != nil {
		return nil, err
	}
	if len(b) < len(kennung)+4 || string(b[:len(kennung)]) != kennung ||
		crc32.ChecksumIEEE(b[:len(b)-4]) != binary.BigEndian.Uint32(b[len(b)-4:]) {
		return nil, errDatei
	}
	b = b[len(kennung) : len(b)-4]
	kaputt := false
	zahl := func() uint64 {
		n, l := binary.Uvarint(b)
		if l <= 0 {
			kaputt = true
			return 0
		}
		b = b[l:]
		return n
	}
	nimm := func() []byte {
		n := zahl()
		if kaputt || n > uint64(len(b)) {
			kaputt = true
			return nil
		}
		s := b[:n:n] // Kapazität begrenzt: Anhängen kopiert, statt zu überschreiben
		b = b[n:]
		return s
	}
	x := Neu()
	n := zahl()
	if n > uint64(len(b)) {
		return nil, errDatei
	}
	x.eintraege = make([]eintrag, n)
	for i := range x.eintraege {
		w := zahl()
		x.eintraege[i] = eintrag{worte: uint32(w), marken: weg}
		x.worte += w
	}
	n = zahl()
	if n > uint64(len(b)) {
		return nil, errDatei
	}
	for i := uint64(0); i < n && !kaputt; i++ {
		name := string(nimm())
		var l liste
		l.anzahl = uint32(zahl())
		if uint64(l.anzahl) > uint64(len(b)) {
			return nil, errDatei
		}
		l.super = make([]sprung, (int(l.anzahl)+blockGroesse-1)/blockGroesse)
		var vor uint32
		for j := range l.super {
			l.super[j] = sprung{letzte: uint32(zahl()), vor: vor, daten: uint32(zahl()), pos: uint32(zahl()), felder: Feld(zahl())}
			vor = l.super[j].letzte
		}
		l.daten, l.pos = nimm(), nimm()
		x.begriffe[name] = uint32(i)
		x.namen = append(x.namen, name)
		x.listen = append(x.listen, l)
		x.neu = append(x.neu, uint32(i))
		x.dreierDazu(name, uint32(i))
	}
	if kaputt || len(b) != 0 {
		return nil, errDatei
	}
	x.einsortieren()
	return x, nil
}
