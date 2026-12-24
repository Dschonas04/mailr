package suche

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var jetzt = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

func finde(x *Index, s string) []uint32 {
	q := Lies(s, jetzt)
	q.Anzahl = 1 << 20
	return x.Suche(q).IDs
}

func erwarte(t *testing.T, x *Index, s string, soll ...uint32) {
	t.Helper()
	ist := finde(x, s)
	slices.Sort(ist)
	if !slices.Equal(ist, soll) && len(ist)+len(soll) > 0 {
		t.Errorf("%q: gefunden %v, erwartet %v", s, ist, soll)
	}
}

func beispiel() *Index {
	x := Neu()
	tag := func(s string) int64 { t, _ := time.Parse("2006-01-02", s); return t.Unix() }
	x.Dazu(Dok{ID: 1, Attribut: Attribut{Datum: tag("2026-09-14"), Marken: Gelesen, Konto: 1, Ordner: 1},
		Betreff: "TECHNIKLADEN: Bestellung erhalten", Von: "TECHNIKLADEN GmbH info@technikladen.example", An: "ada@example.org",
		Text: "Ihre Bestellung im Überblick: 1x NORDLICHT N27, 27-Zoll-Monitor € 219,00"})
	x.Dazu(Dok{ID: 2, Attribut: Attribut{Datum: tag("2026-11-12"), Konto: 1, Ordner: 1, Marken: MitAnhang, Groesse: 6 << 20},
		Betreff: "Ihre Bestellung vom 12.11.2026", Von: "info@platten.example", An: "ada@example.org",
		Text: "4TB Festplatte. Die Rechnungsnummer lautet 1234567", Datei: "Rechnung.pdf"})
	x.Dazu(Dok{ID: 5, Attribut: Attribut{Datum: tag("2026-12-23"), Konto: 2, Ordner: 7, Marken: Markiert},
		Betreff: "Größere Räume für das Praktikum", Von: "Jörg Müller joerg@example.edu", An: "studis@example.edu",
		Text: "Die Rechnung ist offen. Eine offene Rechnung liegt bei."})
	return x
}

func TestSuchsprache(t *testing.T) {
	x := beispiel()
	erwarte(t, x, "monitor", 1)
	erwarte(t, x, "best", 1, 2)
	erwarte(t, x, "bestellung monitor", 1)
	erwarte(t, x, "219,00", 1)
	erwarte(t, x, "219,0", 1)
	erwarte(t, x, "219,01")
	erwarte(t, x, "groessere", 5)
	erwarte(t, x, "GRÖSSERE", 5)
	erwarte(t, x, "von:müller", 5)
	erwarte(t, x, "von:mueller", 5)
	erwarte(t, x, "von:ada")
	erwarte(t, x, "an:ada", 1, 2)
	erwarte(t, x, "von:info@platten.example", 2)
	erwarte(t, x, `"offene rechnung"`, 5)
	erwarte(t, x, `„offene Rechnung“`, 5)
	erwarte(t, x, `"rechnung offene"`)
	erwarte(t, x, `betreff:"offene rechnung"`)
	erwarte(t, x, "=rechnung", 2, 5)
	erwarte(t, x, "text:=rechnung", 5)
	erwarte(t, x, "datei:rechnung", 2)
	erwarte(t, x, "rechnung", 2, 5)
	erwarte(t, x, "*nummer", 2)
	erwarte(t, x, "bestellung -monitor", 2)
	erwarte(t, x, "-bestellung", 5)
	erwarte(t, x, "monitor ODER festplatte", 1, 2)
	erwarte(t, x, "bestellung monitor ODER festplatte ODER räume", 1, 2)
	erwarte(t, x, "ist:ungelesen", 2, 5)
	erwarte(t, x, "-ist:ungelesen", 1)
	erwarte(t, x, "ist:markiert", 5)
	erwarte(t, x, "hat:anhang", 2)
	erwarte(t, x, "groesser:5mb", 2)
	erwarte(t, x, "am:12.11.2026", 2)
	erwarte(t, x, "am:2026-09", 1)
	erwarte(t, x, "nach:2026-10 vor:2026-12", 2)
	erwarte(t, x, "nach:7t", 5)
	erwarte(t, x, "am:gestern", 5)
	erwarte(t, x, "", 1, 2, 5)
	erwarte(t, x, "gibtsnichtxyz")
	if q := Lies("am:quatsch ist:blau", jetzt); len(q.Fehler) != 2 {
		t.Errorf("Fehler nicht gemeldet: %v", q.Fehler)
	}
	if q := Lies(`in:"Gesendete Objekte" -in:Spam konto:arbeit`, jetzt); !slices.Equal(q.OrdnerNamen, []string{"Gesendete Objekte"}) ||
		!slices.Equal(q.OhneOrdnerNamen, []string{"Spam"}) || !slices.Equal(q.KontoNamen, []string{"arbeit"}) {
		t.Errorf("Ordner falsch gelesen: %+v", q)
	}
}

func TestTippfehlerMitHinweis(t *testing.T) {
	x := beispiel()
	for s, soll := range map[string]uint32{"monitro": 1, "festplate": 2, "praktikm": 5, "moniter~": 1} {
		e := x.Suche(Anfrage{Klauseln: Lies(s, jetzt).Klauseln, Anzahl: 9})
		if !slices.Equal(e.IDs, []uint32{soll}) {
			t.Errorf("%s: %v", s, e.IDs)
		}
		if !strings.HasSuffix(s, "~") && len(e.Hinweise) != 1 {
			t.Errorf("%s: Hinweis fehlt", s)
		}
	}
	// Mitten im Wort: „nummer“ steckt in Rechnungsnummer
	if e := x.Suche(Anfrage{Klauseln: Lies("nummer", jetzt).Klauseln, Anzahl: 9}); !slices.Equal(e.IDs, []uint32{2}) || len(e.Hinweise) != 1 {
		t.Errorf("nummer: %+v", e)
	}
}

// Der Index ist für alle Postfächer derselbe. Wörter aus fremder Post dürfen
// weder gefunden noch in einem Hinweis genannt werden.
func TestHinweiseVerratenNichtsFremdes(t *testing.T) {
	x := beispiel()
	for _, s := range []string{"praktikm", "aktikum", "praktikum", "muellr"} {
		q := Lies(s, jetzt)
		q.Konten, q.Anzahl = map[uint32]bool{1: true}, 9
		if e := x.Suche(q); e.Gesamt != 0 || len(e.Hinweise) != 0 {
			t.Errorf("%s: %d Treffer, Hinweise %v", s, e.Gesamt, e.Hinweise)
		}
	}
	// Steht das Wort nur in fremder Post, hilft die Suche trotzdem mit eigener.
	x.Dazu(Dok{ID: 9, Attribut: Attribut{Konto: 1}, Text: "Praktikumsplatz"})
	x.Dazu(Dok{ID: 10, Attribut: Attribut{Konto: 2}, Text: "platzhalter"})
	q := Lies("platz", jetzt)
	q.Konten, q.Anzahl = map[uint32]bool{1: true}, 9
	if e := x.Suche(q); !slices.Equal(e.IDs, []uint32{9}) {
		t.Errorf("%+v", e)
	}
}

func TestReihenfolgeUndSeiten(t *testing.T) {
	x := Neu()
	for i := uint32(1); i <= 1000; i++ {
		b := "Notiz"
		if i == 10 {
			b = "Vertrag"
		}
		x.Dazu(Dok{ID: i, Attribut: Attribut{Datum: int64(i * 7919 % 1000)}, Betreff: b, Text: "vertrag im text"})
	}
	var alle []uint32
	for ab := 0; ab < 1000; ab += 90 {
		e := x.Suche(Anfrage{Klauseln: Lies("vertrag", jetzt).Klauseln, Ab: ab, Anzahl: 90})
		if e.Gesamt != 1000 {
			t.Fatalf("Gesamt %d", e.Gesamt)
		}
		alle = append(alle, e.IDs...)
	}
	if len(alle) != 1000 || !slices.IsSortedFunc(alle, func(a, b uint32) int { return int(b*7919%1000) - int(a*7919%1000) }) {
		t.Error("Seiten ergeben zusammen nicht die ganze Liste nach Datum")
	}
	e := x.Suche(Anfrage{Klauseln: Lies("vertrag", jetzt).Klauseln, NachRelevanz: true, Anzahl: 1})
	if e.IDs[0] != 10 {
		t.Errorf("Betreff zählt mehr als Text: %v", e.IDs)
	}
}

func TestKopienVerschiebenLoeschen(t *testing.T) {
	x := Neu()
	x.Dazu(Dok{ID: 1, Attribut: Attribut{Ordner: 1, Gruppe: 77}, Text: "hallo"})
	x.Dazu(Dok{ID: 2, Attribut: Attribut{Ordner: 2, Gruppe: 77}, Text: "hallo"})
	erwarte(t, x, "hallo", 1)
	if e := x.Suche(Anfrage{Doppelte: true, Anzahl: 9}); e.Gesamt != 2 {
		t.Error("Doppelte fehlen")
	}
	x.Weg(1)
	x.Weg(1)
	erwarte(t, x, "hallo", 2)
	x.Setze(2, Attribut{Ordner: 9, Marken: Gelesen})
	if e := x.Suche(Anfrage{Ordner: map[uint32]bool{9: true}, Anzahl: 9}); !slices.Equal(e.IDs, []uint32{2}) {
		t.Error("nach dem Verschieben nicht im neuen Ordner")
	}
	if x.Stand().Mails != 1 {
		t.Errorf("Stand %+v", x.Stand())
	}
	if x.Dazu(Dok{ID: 2}) {
		t.Error("alte ID angenommen")
	}
}

// ---------- Vergleich mit einer Suche ohne Index ----------

var silben = strings.Fields("rech nung be stel lung ver trag mon tag kun de an ge bot lie fer schein über größe ab c x1 27")

func zufallswort(r *rand.Rand) string {
	n := 1 + r.Intn(3)
	var b strings.Builder
	for range n {
		b.WriteString(silben[int(float64(len(silben))*r.Float64()*r.Float64())])
	}
	return b.String()
}

func zufallstext(r *rand.Rand, n int) string {
	w := make([]string, r.Intn(n+1))
	for i := range w {
		w[i] = zufallswort(r)
	}
	return strings.Join(w, []string{" ", ", ", "\n"}[r.Intn(3)])
}

func passtEinfach(d Dok, w Wort) bool {
	for i, s := range []string{d.Text, d.Betreff, d.Von, d.An, d.Datei} {
		if w.Feld&(1<<i) == 0 {
			continue
		}
		ws := Worte(s)
	naechste:
		for j := 0; j+len(w.Worte) <= len(ws); j++ {
			for k, g := range w.Worte {
				h, letztes := ws[j+k], k == len(w.Worte)-1
				ok := h == g
				if letztes {
					switch w.Art {
					case Anfang:
						ok = strings.HasPrefix(h, g)
					case Mittendrin:
						ok = strings.Contains(h, g)
					case Unscharf:
						ok = abstand(g, h, tippfehler(g)) <= tippfehler(g)
					}
				}
				if !ok {
					continue naechste
				}
			}
			return true
		}
	}
	return false
}

func TestGegenEinfacheSuche(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	x := Neu()
	doks := map[uint32]Dok{}
	id := uint32(0)
	for range 1200 {
		id += 1 + uint32(r.Intn(3)) // Lücken wie nach gelöschten Mails
		d := Dok{ID: id, Attribut: Attribut{Datum: int64(1 + r.Intn(1e6)), Ordner: uint32(r.Intn(4)), Marken: Marke(r.Intn(16))},
			Text: zufallstext(r, 40), Betreff: zufallstext(r, 6), Von: zufallstext(r, 2), An: zufallstext(r, 2), Datei: zufallstext(r, 1)}
		doks[id] = d
		x.Dazu(d)
	}
	for i := range doks {
		if r.Intn(20) == 0 {
			delete(doks, i)
			x.Weg(i)
		}
	}
	pruefe := func(x *Index, runden int) {
		treffer := 0
		for range runden {
			var q Anfrage
			q.Anzahl, q.Doppelte = 1<<20, true
			for range 1 + r.Intn(3) {
				k := Klausel{Nicht: r.Intn(5) == 0}
				for range 1 + r.Intn(5)/3 {
					w := Wort{Feld: alleFelder, Art: Art(r.Intn(5))}
					if r.Intn(3) == 0 {
						w.Feld = Feld(1 << r.Intn(5))
					}
					n := 1
					if w.Art == Folge || w.Art == Anfang && r.Intn(4) == 0 {
						n = 2
					}
					for range n {
						w.Worte = append(w.Worte, Falten(zufallswort(r)))
					}
					letztes := &w.Worte[n-1]
					if w.Art == Anfang || w.Art == Mittendrin {
						*letztes = (*letztes)[:1+r.Intn(len(*letztes))]
					}
					if w.Art == Mittendrin && len(*letztes) < 3 {
						w.Art = Genau
					}
					if w.Art == Anfang && n == 1 && len(x.mitAnfang(*letztes)) == 0 {
						w.Art = Genau // sonst greift absichtlich die großzügige Suche
					}
					k.Alternativen = append(k.Alternativen, w)
				}
				q.Klauseln = append(q.Klauseln, k)
			}
			if r.Intn(3) == 0 {
				q.Ordner = map[uint32]bool{uint32(r.Intn(4)): true}
			}
			if r.Intn(3) == 0 {
				q.Muss = Marke(1 << r.Intn(4))
			}
			if r.Intn(3) == 0 {
				q.Vor = int64(r.Intn(1e6)) + 1
			}
			var soll []uint32
			for i, d := range doks {
				ok := (q.Ordner == nil || q.Ordner[d.Ordner]) && d.Marken&q.Muss == q.Muss && (q.Vor == 0 || d.Datum < q.Vor)
				for _, k := range q.Klauseln {
					eine := slices.ContainsFunc(k.Alternativen, func(w Wort) bool { return passtEinfach(d, w) })
					ok = ok && eine != k.Nicht
				}
				if ok {
					soll = append(soll, i)
				}
			}
			slices.SortFunc(soll, func(a, b uint32) int {
				if c := doks[b].Datum - doks[a].Datum; c != 0 {
					return int(c)
				}
				return int(b) - int(a)
			})
			e := x.Suche(q)
			if !slices.Equal(e.IDs, soll) || e.Gesamt != len(soll) {
				t.Fatalf("Anfrage %+v\nIndex   %d Treffer %v\neinfach %d Treffer %v", q, len(e.IDs), e.IDs, len(soll), soll)
			}
			treffer += len(soll)
		}
		if treffer < runden {
			t.Errorf("zu wenig Treffer (%d), der Vergleich sagt nichts aus", treffer)
		}
	}
	pruefe(x, 500)

	// Nach Speichern, Laden und weiteren Mails muss alles gleich bleiben.
	datei := filepath.Join(t.TempDir(), "index")
	if err := x.Speichere(datei); err != nil {
		t.Fatal(err)
	}
	y, err := Lade(datei)
	if err != nil {
		t.Fatal(err)
	}
	attr := map[uint32]Attribut{}
	for i, d := range doks {
		attr[i] = d.Attribut
	}
	y.NurDiese(attr)
	for range 500 {
		id++
		d := Dok{ID: id, Attribut: Attribut{Datum: int64(1 + r.Intn(1e6))}, Text: zufallstext(r, 40), Betreff: zufallstext(r, 6)}
		doks[id] = d
		y.Dazu(d)
	}
	if y.Stand().Mails != len(doks) {
		t.Errorf("%d Mails, erwartet %d", y.Stand().Mails, len(doks))
	}
	pruefe(y, 200)
}

func TestBeschaedigteDatei(t *testing.T) {
	datei := filepath.Join(t.TempDir(), "index")
	if err := beispiel().Speichere(datei); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(datei)
	for _, i := range []int{3, len(b) / 2, len(b) - 1} {
		k := slices.Clone(b)
		k[i] ^= 0x55
		_ = os.WriteFile(datei, k, 0o600)
		if _, err := Lade(datei); err == nil {
			t.Errorf("Fehler an Stelle %d nicht bemerkt", i)
		}
	}
	_ = os.WriteFile(datei, b[:20], 0o600)
	if _, err := Lade(datei); err == nil {
		t.Error("abgeschnittene Datei angenommen")
	}
}

func TestGleichzeitig(t *testing.T) {
	x := Neu()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 300 {
				finde(x, "rechnung bestellung -monitor")
				finde(x, "rechn~ ODER *trag*")
			}
		})
	}
	r := rand.New(rand.NewSource(1))
	for i := uint32(1); i < 3000; i++ {
		x.Dazu(Dok{ID: i, Text: zufallstext(r, 30)})
		if i%7 == 0 {
			x.Weg(i - 3)
		}
	}
	wg.Wait()
}

func TestAusschnitt(t *testing.T) {
	x := beispiel()
	e := x.Suche(Anfrage{Klauseln: Lies("größ", jetzt).Klauseln, Anzahl: 1})
	st := Ausschnitt(strings.Repeat("Vorspann äöü ", 40)+"und dann größere Räume, danach mehr", e.Passt(), 80)
	var treffer, alles string
	for _, s := range st {
		alles += s.Text
		if s.Treffer {
			treffer += s.Text
		}
	}
	if treffer != "größere" || !strings.HasPrefix(alles, "… ") || strings.ContainsRune(alles, '�') {
		t.Errorf("%q in %q", treffer, alles)
	}
}

func FuzzLies(f *testing.F) {
	for _, s := range []string{`von:"a b" -x ODER y*`, `-"`, `:`, `in:`, `"`, `~`, `*`, `- -`, `am:0t`, `vor:99999j`} {
		f.Add(s)
	}
	x := beispiel()
	f.Fuzz(func(t *testing.T, s string) { finde(x, s) })
}

// ---------- Geschwindigkeit ----------

var (
	gross     *Index
	grossEins sync.Once
)

// grosserIndex: 200.000 Mails mit einem Wortschatz, der wie echte Sprache
// verteilt ist (wenige Wörter sehr häufig, sehr viele selten).
func grosserIndex() *Index {
	grossEins.Do(func() {
		r := rand.New(rand.NewSource(7))
		z := rand.NewZipf(r, 1.07, 3, 300000)
		wort := func() string {
			n := z.Uint64()
			return silben[n%22] + silben[n/22%22] + fmt.Sprintf("%x", n)
		}
		gross = Neu()
		for i := uint32(1); i <= 200000; i++ {
			var b strings.Builder
			for range 40 + r.Intn(160) {
				b.WriteString(wort())
				b.WriteByte(' ')
			}
			if i%5000 == 0 {
				b.WriteString("seltenes gaming monitor")
			}
			gross.Dazu(Dok{ID: i, Attribut: Attribut{Datum: int64(i), Marken: Marke(r.Intn(2))}, Text: b.String(), Betreff: wort() + " " + wort(), Von: wort()})
		}
	})
	return gross
}

func BenchmarkSuche(b *testing.B) {
	x := grosserIndex()
	b.Logf("%+v", x.Stand())
	for _, s := range []string{"monitor", "mon", "rechnung", "re", "rechrech0 rechstel44 seltenes", "rechrech0 nungrech1 berech2", `"gaming monitor"`,
		"*nitor*", "moniotr~", "von:rech ist:ungelesen", "ist:ungelesen", "monitor -rechrech0"} {
		b.Run(s, func(b *testing.B) {
			q := Lies(s, jetzt)
			q.Anzahl = 50
			n := 0
			for b.Loop() {
				n = x.Suche(q).Gesamt
			}
			b.ReportMetric(float64(n), "Treffer")
		})
	}
}

func BenchmarkDazu(b *testing.B) {
	r := rand.New(rand.NewSource(7))
	text := make([]string, 1000)
	for i := range text {
		text[i] = zufallstext(r, 300)
	}
	x := Neu()
	id := uint32(0)
	for b.Loop() {
		id++
		x.Dazu(Dok{ID: id, Text: text[id%1000]})
	}
}
