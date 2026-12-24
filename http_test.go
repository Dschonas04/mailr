package main

import (
	"bufio"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Geht einmal durch alles, was die Oberfläche aufruft und sonst kein Test berührt.
func TestSchnittstelleDerOberflaeche(t *testing.T) {
	p := stelleAuf(t, beispiele()...)

	var o struct {
		Konten []struct {
			Name  string
			Stand Zustand
		}
		Ordner    []Ordner
		Entwuerfe int
	}
	p.ruf("GET", "/api/ordner", nil, &o)
	if len(o.Konten) != 1 || len(o.Ordner) != 9 || o.Ordner[0].Rolle != Eingang || o.Ordner[0].Ungelesen != 5 {
		t.Errorf("Ordner: %+v", o)
	}

	var f Fund
	p.ruf("GET", "/api/suche?q=wandreung&anzahl=2", nil, &f)
	if f.Gesamt != 3 || len(f.Mails) != 2 || len(f.Hinweise) != 1 {
		t.Errorf("Suche: %d gesamt, %d geliefert, %v", f.Gesamt, len(f.Mails), f.Hinweise)
	}
	markiert := false
	for _, s := range f.Mails[0].Titel {
		markiert = markiert || s.Treffer && s.Text == "Wanderung"
	}
	if !markiert {
		t.Errorf("Fundstelle nicht markiert: %+v", f.Mails[0].Titel)
	}
	p.ruf("GET", "/api/suche?ordner="+zahlText(p.ordner("Hochschule").ID)+"&anzahl=50", nil, &f)
	if f.Gesamt != 1 {
		t.Errorf("Ordneransicht: %d", f.Gesamt)
	}

	// Zu große und negative Zahlen dürfen weder abstürzen noch auf eine andere Nummer umschlagen.
	umschlag := strconv.FormatUint(1<<32+uint64(p.ordner("Hochschule").ID), 10)
	f = Fund{}
	if c := p.ruf("GET", "/api/suche?ab=-5&anzahl=9000000000000000000&ordner="+umschlag, nil, &f); c != 200 || f.Gesamt == 1 {
		t.Errorf("Grenzwerte: %d, %d Mails", c, f.Gesamt)
	}

	var k []string
	p.ruf("GET", "/api/kontakte?q=somm", nil, &k)
	if len(k) != 1 || k[0] != `"Mira Sommer" <mira@example.com>` {
		t.Errorf("Kontakte: %v", k)
	}

	var e struct{ ID uint32 }
	p.ruf("POST", "/api/entwuerfe/0", Brief{An: "a@example.org", Betreff: "eins"}, &e)
	alt := e.ID
	p.ruf("POST", "/api/entwuerfe/"+zahlText(alt), Brief{An: "a@example.org", Betreff: "zwei"}, &e)
	var l []struct {
		ID    uint32
		Brief Brief
	}
	p.ruf("GET", "/api/entwuerfe", nil, &l)
	if e.ID != alt || len(l) != 1 || l[0].Brief.Betreff != "zwei" {
		t.Errorf("Entwürfe: %+v", l)
	}
	if err := p.a.sp.loescheEntwurf("konto:eva", alt); err != nil {
		t.Fatal(err)
	}
	if p.ruf("GET", "/api/entwuerfe", nil, &l); len(l) != 1 {
		t.Error("fremde Person konnte den Entwurf löschen")
	}
	p.ruf("DELETE", "/api/entwuerfe/"+zahlText(alt), nil, nil)
	if p.ruf("GET", "/api/entwuerfe", nil, &l); len(l) != 0 {
		t.Error("Entwurf bleibt")
	}

	var r Regel
	p.ruf("POST", "/api/regeln", Regel{Suche: "x", Stern: true}, &r)
	var rl []Regel
	if p.ruf("GET", "/api/regeln", nil, &rl); len(rl) != 1 || rl[0].Name != "x" {
		t.Errorf("Regeln: %+v", rl)
	}
	p.ruf("DELETE", "/api/regeln/"+zahlText(r.ID), nil, nil)
	if p.ruf("GET", "/api/regeln", nil, &rl); len(rl) != 0 {
		t.Error("Regel bleibt")
	}

	var s struct{ Schluessel string }
	p.ruf("POST", "/api/zugaenge", obj{"name": "Claude", "sortieren": true}, &s)
	var z []Zugang
	if p.ruf("GET", "/api/zugaenge", nil, &z); len(z) != 1 || !z[0].Sortieren || !strings.HasPrefix(s.Schluessel, "mailr_") {
		t.Errorf("Zugänge: %+v", z)
	}
	p.ruf("DELETE", "/api/zugaenge/"+zahlText(z[0].ID), nil, nil)
	if _, gilt := p.a.sp.zugang(&http.Request{Header: http.Header{"Authorization": {"Bearer " + s.Schluessel}}}); gilt {
		t.Error("gesperrter Schlüssel gilt noch")
	}

	var v struct {
		Konto   Konto
		Hinweis string
	}
	if p.ruf("GET", "/api/konten/vorschlag?adresse=a@web.de", nil, &v); v.Konto.IMAPHost != "imap.web.de" || v.Hinweis == "" {
		t.Errorf("Vorschlag: %+v", v)
	}
	if c := p.ruf("POST", "/api/abrufen", obj{}, nil); c != 200 {
		t.Errorf("Abrufen: %d", c)
	}
	for _, seite := range []string{"/", "/einstellungen", "/statisch/post.js", "/statisch/symbole.svg", "/favicon.svg"} {
		if c := p.ruf("GET", seite, nil, nil); c != 200 {
			t.Errorf("%s: %d", seite, c)
		}
	}
}

func TestOffenesFensterErfaehrtNeues(t *testing.T) {
	p := stelleAuf(t)
	a, err := http.Get(p.web.URL + "/api/ereignisse")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Body.Close()
	da := make(chan bool, 1)
	go func() {
		z := bufio.NewScanner(a.Body)
		for z.Scan() {
			if z.Text() == "data: neu" {
				da <- true
				return
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	_ = p.post.Lege("INBOX", beispiele()[0].roh(), time.Now())
	select {
	case <-da:
	case <-time.After(10 * time.Second):
		t.Error("keine Meldung")
	}
}
