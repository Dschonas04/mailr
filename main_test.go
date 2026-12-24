package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mailr/suche"

	"github.com/Dschonas04/baukasten/sso"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const ich = "lokal"

type pruefstand struct {
	t    *testing.T
	a    *App
	post *Postamt
	k    Konto
	web  *httptest.Server
	aus  func()
}

func stelleAuf(t *testing.T, mails ...beispiel) *pruefstand {
	t.Helper()
	log.SetOutput(io.Discard)
	t.Setenv("MAILR_SSO_AUS", "1")
	post, err := neuesPostamt()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(post.Zu)
	for _, m := range mails {
		if err := post.Lege(m.ordner, m.roh(), time.Now().Add(-m.vor), m.flags...); err != nil {
			t.Fatal(err)
		}
	}
	p := &pruefstand{t: t, post: post, k: post.Konto(ich)}
	p.starte(t.TempDir())
	if err := p.a.sp.speichereKonto(&p.k); err != nil {
		t.Fatal(err)
	}
	p.a.ab.Starte(p.k)
	p.bis("abgeglichen", func() bool { return p.a.ab.Zustand(p.k.ID).Text == "aktuell" })
	return p
}

func (p *pruefstand) starte(pfad string) {
	p.t.Helper()
	sp, err := oeffneSpeicher(pfad)
	if err != nil {
		p.t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	p.a = neueApp(ctx, sp, sso.NeuesSSO("Mailr", filepath.Join(pfad, "sso.json"), "MAILR_SSO_AUS"), nil)
	p.a.ab.pause = 50 * time.Millisecond
	p.web = httptest.NewServer(p.a.wege())
	zu := false
	p.aus = func() {
		if !zu {
			zu = true
			stop()
			p.web.CloseClientConnections()
			p.web.Close()
			p.a.ab.wartet.Wait()
			if err := sp.Zu(); err != nil {
				p.t.Error(err)
			}
		}
	}
	p.t.Cleanup(p.aus)
}

func (p *pruefstand) bis(was string, f func() bool) {
	p.t.Helper()
	for ende := time.Now().Add(15 * time.Second); time.Now().Before(ende); time.Sleep(15 * time.Millisecond) {
		if f() {
			return
		}
	}
	p.t.Fatalf("nach 15 s nicht: %s (%+v)", was, p.a.ab.Zustand(p.k.ID))
}

func (p *pruefstand) finde(zeile string) []Treffer {
	p.t.Helper()
	f, err := p.a.suche(ich, Suchwunsch{Zeile: zeile, Anzahl: 100})
	if err != nil {
		p.t.Fatal(err)
	}
	return f.Mails
}

func (p *pruefstand) eine(zeile string) Treffer {
	p.t.Helper()
	m := p.finde(zeile)
	if len(m) != 1 {
		p.t.Fatalf("%q: %d Mails statt einer", zeile, len(m))
	}
	return m[0]
}

func (p *pruefstand) ordner(name string) Ordner {
	p.t.Helper()
	o, err := p.a.sp.ordner("o.name=?", name)
	if err != nil || len(o) != 1 {
		p.t.Fatalf("Ordner %s: %v %v", name, o, err)
	}
	return o[0]
}

// dort fragt den IMAP-Server selbst, nicht die eigene Datenbank.
func (p *pruefstand) dort(ordner string) map[string][]imap.Flag {
	p.t.Helper()
	c, err := verbinde(context.Background(), p.k, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	defer c.Close()
	aus := map[string][]imap.Flag{}
	s, err := c.Select(ordner, nil).Wait()
	if err != nil {
		p.t.Fatal(err)
	}
	if s.NumMessages == 0 {
		return aus
	}
	alle := imap.SeqSet{}
	alle.AddRange(1, 0)
	m, err := c.Fetch(alle, &imap.FetchOptions{Envelope: true, Flags: true}).Collect()
	if err != nil {
		p.t.Fatal(err)
	}
	for _, x := range m {
		aus[x.Envelope.Subject] = x.Flags
	}
	return aus
}

func (p *pruefstand) aufServer(ordner string, f func(c *imapclient.Client) error) {
	p.t.Helper()
	c, err := verbinde(context.Background(), p.k, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Select(ordner, nil).Wait(); err != nil {
		p.t.Fatal(err)
	}
	if err := f(c); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pruefstand) ruf(methode, weg string, inhalt any, ziel any) int {
	p.t.Helper()
	var b io.Reader
	if inhalt != nil {
		j, _ := json.Marshal(inhalt)
		b = bytes.NewReader(j)
	}
	r, _ := http.NewRequest(methode, p.web.URL+weg, b)
	r.Header.Set("X-Mailr", "1")
	r.Header.Set("Origin", p.web.URL)
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	defer a.Body.Close()
	roh, _ := io.ReadAll(a.Body)
	if ziel != nil {
		if err := json.Unmarshal(roh, ziel); err != nil {
			p.t.Fatalf("%s %s: %d %s", methode, weg, a.StatusCode, roh)
		}
	}
	return a.StatusCode
}

func TestErsterAbgleichUndSuche(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	if n := len(p.finde("in:eingang")); n != 11 {
		t.Errorf("%d Mails im Eingang, erwartet 11", n)
	}
	if m := p.eine("monitor rechnung hat:anhang"); m.Absender != "Technikladen" || m.Marken&uint8(suche.MitAnhang) == 0 {
		t.Errorf("%+v", m)
	}
	if n := len(p.finde("gewonnen")); n != 0 {
		t.Error("Spam erscheint ohne Nachfrage")
	}
	if n := len(p.finde("gewonnen in:spam")); n != 1 {
		t.Error("in:spam findet nichts")
	}
	if n := len(p.finde("in:rechnungen")); n != 1 {
		t.Error("Unterordner nicht am letzten Namensteil erkannt")
	}
	if m := p.eine("von:müller"); m.Marken&uint8(suche.Markiert) == 0 {
		t.Error("Stern vom Server fehlt")
	}
	var d struct {
		Gespraech []any
	}
	if c := p.ruf("GET", "/api/mail/"+zahlText(p.eine("kaffee").ID), nil, &d); c != 200 || len(d.Gespraech) != 3 {
		t.Errorf("Gespräch: %d, %d Mails statt 3", c, len(d.Gespraech))
	}
}

func zahlText(n uint32) string { b, _ := json.Marshal(n); return string(b) }

func TestAenderungenVomServer(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	neu := beispiel{ordner: "INBOX", nr: 99, von: "Neu <neu@example.org>", betreff: "Frisch eingetroffen", text: "Hallo"}
	if err := p.post.Lege("INBOX", neu.roh(), time.Now()); err != nil {
		t.Fatal(err)
	}
	p.bis("neue Mail kommt von selbst", func() bool { return len(p.finde("frisch")) == 1 })

	uid := imap.UIDSetNum(imap.UID(p.eine("suppen").uid))
	p.aufServer("INBOX", func(c *imapclient.Client) error {
		return c.Store(uid, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagSeen, imap.FlagFlagged}}, nil).Close()
	})
	p.bis("Stern vom Handy kommt an", func() bool { return len(p.finde("suppen ist:markiert ist:gelesen")) == 1 })

	p.aufServer("INBOX", func(c *imapclient.Client) error {
		if err := c.Store(uid, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		return c.UIDExpunge(uid).Close()
	})
	p.bis("anderswo gelöschte Mail verschwindet", func() bool { return len(p.finde("suppen")) == 0 })

	p.aufServer("INBOX", func(c *imapclient.Client) error {
		if err := c.Create("Neuer Ordner", nil).Wait(); err != nil {
			return err
		}
		return c.Delete("Reisen").Wait()
	})
	p.a.ab.Anstossen(p.k.ID)
	p.bis("Ordnerliste folgt dem Server", func() bool {
		a, _ := p.a.sp.ordner("o.name='Neuer Ordner'")
		b, _ := p.a.sp.ordner("o.name='Reisen'")
		return len(a) == 1 && len(b) == 0
	})
}

// Mails, die genau dann eintreffen, wenn der Abgleich endet, dürfen nicht bis
// zur nächsten Abfrage liegen bleiben.
func TestMailInDerLueckeVorDemWarten(t *testing.T) {
	p := stelleAuf(t)
	for i := range 25 {
		b := beispiel{ordner: "INBOX", nr: 5000 + i, von: "L <l@example.org>", betreff: "Lückenmail", text: "x"}
		if err := p.post.Lege("INBOX", b.roh(), time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(i) * 200 * time.Microsecond)
	}
	p.bis("alle da", func() bool { return len(p.finde("lückenmail")) == 25 })
}

func TestAktionenWirkenAufDemServer(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	m := p.eine("suppen")
	if c := p.ruf("POST", "/api/aktion", obj{"ids": []uint32{m.ID}, "art": "gelesen"}, nil); c != 200 {
		t.Fatal(c)
	}
	if f := p.dort("INBOX")["Fünf Suppen für kalte Tage"]; len(f) == 0 {
		t.Error("gelesen fehlt auf dem Server")
	}
	ziel := p.ordner("Hochschule")
	if c := p.ruf("POST", "/api/aktion", obj{"ids": []uint32{m.ID}, "art": "verschieben", "ordner": ziel.ID}, nil); c != 200 {
		t.Fatal(c)
	}
	n := p.eine("suppen")
	if n.ID != m.ID || n.Ordner != ziel.ID {
		t.Errorf("nach dem Verschieben %+v", n.Mail)
	}
	if _, ok := p.dort("Hochschule")["Fünf Suppen für kalte Tage"]; !ok {
		t.Error("auf dem Server nicht verschoben")
	}
	// Ein Abgleich danach darf nichts verdoppeln oder verlieren.
	p.a.ab.Anstossen(p.k.ID)
	time.Sleep(200 * time.Millisecond)
	p.eine("suppen")

	if c := p.ruf("POST", "/api/aktion", obj{"ids": []uint32{m.ID}, "art": "loeschen"}, nil); c != 400 {
		t.Error("endgültig löschen ging außerhalb des Papierkorbs")
	}
	for _, art := range []string{"papierkorb", "loeschen"} {
		if c := p.ruf("POST", "/api/aktion", obj{"ids": []uint32{m.ID}, "art": art}, nil); c != 200 {
			t.Fatalf("%s: %d", art, c)
		}
	}
	if len(p.finde("suppen in:papierkorb")) != 0 || len(p.dort("Papierkorb")) != 0 {
		t.Error("nicht gelöscht")
	}
	if _, err := os.Stat(p.a.sp.rohPfad(m.hash)); !os.IsNotExist(err) {
		t.Error("Original liegt noch auf der Platte")
	}
}

func TestSendenMitAnhangUndAntwort(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	m := p.eine("kaffee")
	var b bytes.Buffer
	f := multipart.NewWriter(&b)
	brief, _ := json.Marshal(Brief{Konto: p.k.ID, An: `"Sommer, Mira" <mira@example.com>`, Bcc: "geheim@example.com",
		Betreff: "Re: Grüße\r\nX-Falsch: ja", Text: "Schöne Grüße\n.\nEnde", Antwort: m.ID})
	_ = f.WriteField("brief", string(brief))
	w, _ := f.CreateFormFile("datei", "Übersicht für Mira.pdf")
	_, _ = w.Write([]byte("%PDF inhalt"))
	f.Close()
	r, _ := http.NewRequest("POST", p.web.URL+"/api/senden", &b)
	r.Header.Set("Content-Type", f.FormDataContentType())
	r.Header.Set("X-Mailr", "1")
	r.Header.Set("Origin", p.web.URL)
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Body.Close()
	if a.StatusCode != 200 {
		x, _ := io.ReadAll(a.Body)
		t.Fatalf("%d %s", a.StatusCode, x)
	}
	p.bis("Mail ist angekommen und als Kopie abgelegt", func() bool {
		return len(p.finde("schöne grüße in:eingang")) == 1 && len(p.finde("schöne grüße in:gesendet")) == 1
	})
	x := p.eine("schöne grüße in:eingang")
	roh, err := p.a.sp.hole(x.hash)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(roh), "geheim@") {
		t.Error("Bcc steht in der Mail")
	}
	n := liesNachricht(roh)
	if strings.Contains(string(roh), "\r\nX-Falsch:") || n.Betreff != "Re: Grüße X-Falsch: ja" {
		t.Errorf("Zeilenumbruch im Betreff: %q", n.Betreff)
	}
	if len(n.Bezuege) == 0 || n.Bezuege[0] != "demo-1@example.org" {
		t.Errorf("Bezug fehlt: %v", n.Bezuege)
	}
	if strings.ReplaceAll(strings.TrimSpace(n.Text), "\r\n", "\n") != "Schöne Grüße\n.\nEnde" {
		t.Errorf("Text %q", n.Text)
	}
	if len(n.Anhaenge) != 1 || n.Anhaenge[0].Name != "Übersicht für Mira.pdf" {
		t.Errorf("Anhang %+v", n.Anhaenge)
	}
	if _, inhalt, ok := holeAnhang(roh, n.Anhaenge[0].Nr); !ok || string(inhalt) != "%PDF inhalt" {
		t.Errorf("Anhang verändert: %q", inhalt)
	}
	p.bis("beantwortet", func() bool { return len(p.finde("kaffee ist:beantwortet")) == 1 })
}

// Verschieben, während der Abgleich läuft: keine Mail darf verschwinden,
// auch nicht für einen Augenblick, und jede behält ihre Nummer.
func TestVerschiebenWaehrendAbgleich(t *testing.T) {
	var viele []beispiel
	for i := range 40 {
		viele = append(viele, beispiel{ordner: "INBOX", nr: 1000 + i, von: "V <v@example.org>", betreff: "Stapelmail", text: "Nummer"})
	}
	p := stelleAuf(t, viele...)
	ziele := []Ordner{p.ordner("Reisen"), p.ordner("Hochschule"), p.ordner("INBOX")}
	alle := p.finde("stapelmail")
	ids := map[uint32]bool{}
	for _, m := range alle {
		ids[m.ID] = true
	}
	for runde := range 60 {
		p.a.ab.Anstossen(p.k.ID)
		m := alle[runde%len(alle)]
		if err := p.a.ab.Verschiebe(ich, []uint32{m.ID}, ziele[runde%3]); err != nil {
			t.Fatal(err)
		}
		if n := p.finde("stapelmail"); len(n) != len(alle) {
			t.Fatalf("Runde %d: %d statt %d Mails", runde, len(n), len(alle))
		}
	}
	for _, m := range p.finde("stapelmail") {
		if !ids[m.ID] {
			t.Errorf("Mail %d hat eine neue Nummer", m.ID)
		}
	}
}

func TestRegeln(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	ziel := p.ordner("Einkauf/Rechnungen").ID
	var r Regel
	if c := p.ruf("POST", "/api/regeln", Regel{Suche: "rechnung ODER stromrechnung hat:anhang", Ordner: &ziel, Gelesen: true}, &r); c != 200 {
		t.Fatal(c)
	}
	var n struct{ Anzahl int }
	p.ruf("POST", "/api/regeln/"+zahlText(r.ID)+"/anwenden", obj{}, &n)
	if n.Anzahl != 2 || len(p.finde("in:rechnungen ist:gelesen")) != 3 {
		t.Errorf("%d einsortiert, %d im Ordner", n.Anzahl, len(p.finde("in:rechnungen")))
	}
	neu := beispiel{ordner: "INBOX", nr: 77, von: "Laden <l@example.org>", betreff: "Rechnung 77", text: "anbei", anhang: "r.pdf"}
	_ = p.post.Lege("INBOX", neu.roh(), time.Now())
	p.bis("neue Rechnung wird einsortiert", func() bool { return len(p.finde(`"rechnung 77" in:rechnungen ist:gelesen`)) == 1 })
	ohne := beispiel{ordner: "INBOX", nr: 78, von: "Laden <l@example.org>", betreff: "Rechnung 78", text: "ohne Anhang"}
	_ = p.post.Lege("INBOX", ohne.roh(), time.Now())
	p.bis("andere Mail bleibt", func() bool { return len(p.finde(`"rechnung 78" in:eingang`)) == 1 })
	if c := p.ruf("POST", "/api/regeln", Regel{Suche: "am:quatsch", Ordner: &ziel}, nil); c != 400 {
		t.Error("Regel mit unverständlicher Suche angenommen")
	}
}

func TestNeustartBehaeltAlles(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	vorher := len(p.finde(""))
	m := p.eine("suppen")
	pfad := p.a.sp.pfad
	datei := p.a.sp.datei
	p.aus()
	if _, err := os.Stat(datei); err != nil {
		t.Fatalf("kein Abzug des Index: %v", err)
	}
	p.starte(pfad)
	if n := p.eine("suppen"); n.ID != m.ID || len(p.finde("")) != vorher {
		t.Error("nach dem Neustart fehlt etwas")
	}
	k, err := p.a.sp.konto(ich, p.k.ID)
	if err != nil || k.Kennwort != demoKennwort {
		t.Error("Passwort nach dem Neustart nicht lesbar")
	}
	p.aus()
	// Beschädigter Abzug: aus der Datenbank neu aufbauen
	_ = os.WriteFile(datei, []byte("kaputt"), 0o600)
	p.starte(pfad)
	if len(p.finde("")) != vorher || len(p.finde("suppen")) != 1 {
		t.Error("Neuaufbau unvollständig")
	}
}

func TestFremdePostfaecherBleibenFremd(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	m := p.eine("suppen")
	const fremd = "konto:eva"
	if f, _ := p.a.suche(fremd, Suchwunsch{Zeile: "suppen", Anzahl: 9}); f.Gesamt != 0 {
		t.Error("fremde Suche sieht Mails")
	}
	if f, _ := p.a.suche(fremd, Suchwunsch{Ordner: m.Ordner, Anzahl: 9}); f.Gesamt != 0 {
		t.Error("fremde Suche sieht Mails über die Ordnernummer")
	}
	if err := p.a.ab.Verschiebe(fremd, []uint32{m.ID}, p.ordner("Spam")); err == nil {
		t.Error("fremdes Verschieben ging")
	}
	if err := p.a.sende(context.Background(), fremd, Brief{Konto: p.k.ID, An: "a@example.org"}); err == nil {
		t.Error("Senden über ein fremdes Konto ging")
	}
	ziel := m.Ordner
	if err := p.a.speichereRegel(fremd, &Regel{Suche: "x", Ordner: &ziel}); err == nil {
		t.Error("Regel auf fremden Ordner ging")
	}
	for weg, h := range map[string]behandlung{"mail": p.a.apiMail, "html": p.a.apiHTML, "quelle": p.a.apiQuelle, "anhang": p.a.apiAnhang, "konto": p.a.apiKontoWeg} {
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("id", zahlText(map[bool]uint32{true: p.k.ID, false: m.ID}[weg == "konto"]))
		w := httptest.NewRecorder()
		if h(w, r, fremd); w.Code != 404 {
			t.Errorf("%s: %d statt 404", weg, w.Code)
		}
	}
}

func TestGeloeschtesKontoVerliertAlles(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	log.SetOutput(io.Discard)
	const eva = "konto:eva"
	s, _ := p.a.sp.neuerZugang(eva, "Claude", true)
	ruf := func() int {
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		r.Header.Set("Authorization", "Bearer "+s)
		w := httptest.NewRecorder()
		p.a.mcp(w, r)
		return w.Code
	}
	p.a.sso = sso.NeuesSSO("Mailr", filepath.Join(t.TempDir(), "sso.json"), "GIBTSNICHT")
	if ruf() != 401 {
		t.Error("Schlüssel gilt ohne Konto")
	}
	p.a.sso.TestKontoDazu(sso.Konto{Name: "eva", Hash: "x"})
	if c := ruf(); c != 200 {
		t.Errorf("Schlüssel mit Konto: %d", c)
	}
	if err := p.a.kontoWeg(context.Background(), eva); err != nil || ruf() != 401 {
		t.Errorf("Schlüssel überlebt das Löschen: %v", err)
	}
	if err := p.a.kontoWeg(context.Background(), ich); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = p.a.sp.db.QueryRow("SELECT (SELECT COUNT(*) FROM mails)+(SELECT COUNT(*) FROM konten)+(SELECT COUNT(*) FROM texte)").Scan(&n)
	if n != 0 || p.a.sp.index.Stand().Mails != 0 {
		t.Errorf("%d Reste", n)
	}
}

func TestGesperrteZiele(t *testing.T) {
	p := stelleAuf(t)
	nurEntfernte.Store(true)
	defer nurEntfernte.Store(false)
	// Geprüft wird beim Verbinden, auch für IPv4 in IPv6 und beim Senden.
	for _, host := range []string{"127.0.0.1", "localhost", "::ffff:127.0.0.1", "0.0.0.0"} {
		k := p.k
		k.IMAPHost, k.SMTPHost = host, host
		if c, err := verbinde(context.Background(), k, nil); err == nil {
			c.Close()
			t.Errorf("IMAP zu %s ging", host)
		}
		if err := versende(context.Background(), k, []byte("x"), []string{"a@example.org"}); err == nil || !strings.Contains(err.Error(), "gesperrt") {
			t.Errorf("SMTP zu %s: %v", host, err)
		}
	}
	for ip, gesperrt := range map[string]bool{"169.254.169.254": true, "::1": true, "224.0.0.1": true, "10.0.0.9": false, "142.250.1.1": false} {
		if gesperrteIP(net.ParseIP(ip)) != gesperrt {
			t.Errorf("%s falsch eingeordnet", ip)
		}
	}
	if p.a.zielErlaubt(Konto{IMAPPort: 6443, SMTPPort: 465}) == nil || p.a.zielErlaubt(Konto{IMAPPort: 993, SMTPPort: 587}) != nil {
		t.Error("Ports")
	}
}

func TestZugangFolgtDerFreigabeliste(t *testing.T) {
	p := stelleAuf(t)
	p.a.sso = sso.NeuesSSO("Mailr", filepath.Join(t.TempDir(), "sso.json"), "GIBTSNICHT")
	k := sso.SSOKonfig{Aktiv: true, Aussteller: "https://idp.example", ClientID: "mailr", Geheimnis: "x", Erlaubt: "ada"}
	p.a.sso.TestKonfig(k)
	const ada = "oidc:https://idp.example|1"
	if p.a.besitzerGilt(ada) {
		t.Error("gilt ohne Anmeldung")
	}
	p.a.besuch(ada)
	if !p.a.besitzerGilt(ada) {
		t.Error("gilt nach der Anmeldung nicht")
	}
	k.Erlaubt = "eva"
	p.a.sso.TestKonfig(k)
	if p.a.besitzerGilt(ada) {
		t.Error("gilt trotz neuer Freigabeliste")
	}
	p.a.besuch(ada)
	_, _ = p.a.sp.db.Exec("UPDATE besuche SET zeit=zeit-?", int(besuchFrist.Seconds())+1)
	if p.a.besitzerGilt(ada) {
		t.Error("gilt nach Ablauf der Frist")
	}
}

func TestSchutzDerSchnittstelle(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	senden := func(kopf map[string]string) int {
		r, _ := http.NewRequest("POST", p.web.URL+"/api/aktion", strings.NewReader(`{"ids":[1],"art":"papierkorb"}`))
		for k, v := range kopf {
			r.Header.Set(k, v)
		}
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		return a.StatusCode
	}
	if senden(nil) != 403 || senden(map[string]string{"X-Mailr": "1", "Origin": "https://boese.example"}) != 403 {
		t.Error("Anfrage von fremder Seite angenommen")
	}
	a, _ := http.Get(p.web.URL + "/api/konten")
	b, _ := io.ReadAll(a.Body)
	a.Body.Close()
	if bytes.Contains(b, []byte(`"`+demoKennwort+`"`)) || bytes.Contains(b, []byte("kennwort")) {
		t.Errorf("Passwort in der Antwort: %s", b)
	}
	var geheim []byte
	_ = p.a.sp.db.QueryRow("SELECT kennwort FROM konten").Scan(&geheim)
	if bytes.Contains(geheim, []byte(demoKennwort)) || len(geheim) == 0 {
		t.Error("Passwort liegt offen in der Datenbank")
	}
	// Mit gespeichertem Passwort darf niemand auf einen anderen Server umlenken.
	k := p.k
	k.Kennwort, k.IMAPHost = "", "localhost"
	if c := p.ruf("POST", "/api/konten", k, nil); c != 400 {
		t.Errorf("Serverwechsel ohne Passwort: %d", c)
	}
}

func TestOhneAnmeldungIstAllesZu(t *testing.T) {
	log.SetOutput(io.Discard)
	pfad := t.TempDir()
	sp, err := oeffneSpeicher(pfad)
	if err != nil {
		t.Fatal(err)
	}
	defer sp.Zu()
	a := neueApp(context.Background(), sp, sso.NeuesSSO("Mailr", filepath.Join(pfad, "sso.json"), "MAILR_SSO_AUS"), nil)
	for weg, code := range map[string]int{"/api/ordner": 401, "/api/suche": 401, "/": 302, "/einstellungen": 302, "/mcp": 401, "/healthz": 200} {
		w := httptest.NewRecorder()
		a.wege().ServeHTTP(w, httptest.NewRequest("GET", weg, nil))
		if w.Code != code {
			t.Errorf("%s: %d statt %d", weg, w.Code, code)
		}
	}
}

func TestLokalNurMitToken(t *testing.T) {
	log.SetOutput(io.Discard)
	h := nurMitToken(strings.Repeat("a", 40), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, f := range []struct {
		weg, token string
		code       int
	}{{"/", "", 403}, {"/api/ordner", "falsch", 403}, {"/healthz", "", 403}, {"/", strings.Repeat("a", 40), 204}, {"/mcp", "", 204}, {"/mcp/../api/ordner", "", 403}} {
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = f.weg
		r.Header.Set("X-Mailr-Lokal", f.token)
		w := httptest.NewRecorder()
		if h.ServeHTTP(w, r); w.Code != f.code {
			t.Errorf("%s mit %q: %d statt %d", f.weg, f.token, w.Code, f.code)
		}
	}
}

func TestFalschesPasswort(t *testing.T) {
	p := stelleAuf(t)
	k := p.k
	k.ID, k.Kennwort = 0, "falsch"
	var d struct{ Fehler string }
	if c := p.ruf("POST", "/api/konten", k, &d); c != 400 || !strings.Contains(d.Fehler, "Anmeldung") {
		t.Errorf("%d %q", c, d.Fehler)
	}
}

func TestMCP(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	lesen, err := p.a.sp.neuerZugang(ich, "lesen", false)
	if err != nil {
		t.Fatal(err)
	}
	sortieren, _ := p.a.sp.neuerZugang(ich, "sortieren", true)
	if s, _ := p.a.sp.neuerZugang("konto:weg", "ohne Konto", true); p.a.besitzerGilt("konto:weg") || s == "" {
		t.Error("Zugang ohne Konto gilt")
	}
	leer, _ := p.a.sp.neuerZugang("konto:eva", "fremd", true)
	p.a.gueltig = func(string) bool { return true } // hier geht es um die Trennung der Postfächer
	var offen int
	_ = p.a.sp.db.QueryRow("SELECT COUNT(*) FROM zugaenge WHERE hash LIKE '%mailr_%'").Scan(&offen)
	if offen != 0 {
		t.Error("Schlüssel liegt offen in der Datenbank")
	}
	ruf := func(schluessel, methode string, param any) (code int, d struct {
		Result struct {
			IsError bool
			Tools   []struct{ Name string }
			Content []struct{ Text string }
		}
		Error *struct{ Code int }
	}) {
		j, _ := json.Marshal(obj{"jsonrpc": "2.0", "id": 1, "method": methode, "params": param})
		r, _ := http.NewRequest("POST", p.web.URL+"/mcp", bytes.NewReader(j))
		r.Header.Set("Authorization", "Bearer "+schluessel)
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Body.Close()
		_ = json.NewDecoder(a.Body).Decode(&d)
		return a.StatusCode, d
	}
	werkzeug := func(s, name string, arg any) (string, bool) {
		_, d := ruf(s, "tools/call", obj{"name": name, "arguments": arg})
		if d.Error != nil || d.Result.IsError || len(d.Result.Content) == 0 {
			return "", false
		}
		return d.Result.Content[0].Text, true
	}
	if c, _ := ruf("mailr_falsch", "tools/list", nil); c != 401 {
		t.Errorf("falscher Schlüssel: %d", c)
	}
	_, l := ruf(lesen, "tools/list", nil)
	_, s := ruf(sortieren, "tools/list", nil)
	if len(l.Result.Tools) != 6 || len(s.Result.Tools) != len(werkzeuge) {
		t.Errorf("Werkzeuge: %d und %d", len(l.Result.Tools), len(s.Result.Tools))
	}
	for _, w := range werkzeuge {
		if strings.Contains(w.name, "loesch") || strings.HasPrefix(w.name, "send") {
			t.Errorf("%s: ein Modell darf weder senden noch löschen", w.name)
		}
	}
	txt, ok := werkzeug(lesen, "mails_suchen", obj{"suche": "monitor nach:7t"})
	if !ok || !strings.Contains(txt, "Technikladen") {
		t.Errorf("Suche: %v %s", ok, txt)
	}
	m := p.eine("suppen")
	if txt, ok := werkzeug(lesen, "mail_lesen", obj{"id": m.ID}); !ok || !strings.Contains(txt, "Suppentopf") {
		t.Errorf("Lesen: %s", txt)
	}
	if txt, ok := werkzeug(lesen, "absender_zaehlen", obj{"suche": "in:eingang"}); !ok || !strings.Contains(txt, `"adresse":"mira@example.com","name":"Mira Sommer","anzahl":2`) {
		t.Errorf("Absender: %s", txt)
	}
	if txt, ok := werkzeug(lesen, "absender_zaehlen", obj{"suche": "in:eingang", "anzahl": -1}); !ok || !strings.Contains(txt, `"absender":[]`) {
		t.Errorf("Absender mit negativer Anzahl: %v %s", ok, txt)
	}
	ziel := p.ordner("Reisen").ID
	schiebe := obj{"ids": []uint32{m.ID}, "ordner_id": ziel}
	if _, ok := werkzeug(lesen, "mails_verschieben", schiebe); ok {
		t.Error("Lesezugang konnte verschieben")
	}
	for _, name := range []string{"mails_suchen", "mail_lesen", "mails_verschieben"} {
		arg := map[string]obj{"mails_suchen": {"suche": "suppen"}, "mail_lesen": {"id": m.ID}, "mails_verschieben": schiebe}[name]
		if txt, ok := werkzeug(leer, name, arg); ok && strings.Contains(txt, "Suppen") || ok && name != "mails_suchen" {
			t.Errorf("fremder Zugang kam über %s heran: %s", name, txt)
		}
	}
	for _, name := range []string{"Papierkorb", "Spam"} {
		if _, ok := werkzeug(sortieren, "mails_verschieben", obj{"ids": []uint32{m.ID}, "ordner_id": p.ordner(name).ID}); ok {
			t.Errorf("KI durfte nach %s verschieben", name)
		}
	}
	if _, ok := werkzeug(sortieren, "mails_verschieben", schiebe); !ok || p.eine("suppen").Ordner != ziel {
		t.Error("Verschieben ging nicht")
	}
	if txt, ok := werkzeug(sortieren, "regel_anlegen", obj{"name": "Strom", "suche": "von:stadtwerke", "ordner_id": ziel, "bestehende": true}); !ok || !strings.Contains(txt, `"verschoben":1`) {
		t.Errorf("Regel: %s", txt)
	}
	if _, ok := werkzeug(sortieren, "entwurf_anlegen", obj{"an": "a@example.org", "betreff": "x", "text": "y", "antwort_auf": m.ID}); !ok {
		t.Error("Entwurf ging nicht")
	}
	if len(p.finde("in:gesendet")) != 1 {
		t.Error("ein Entwurf wurde gesendet")
	}
	if _, ok := werkzeug(lesen, "mails_suchen", obj{"unsinn": 1}); ok {
		t.Error("unbekannter Parameter angenommen")
	}
}

func TestKI(t *testing.T) {
	p := stelleAuf(t, beispiele()...)
	antwort := ""
	var gesehen string
	modell := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gesehen = string(b)
		_ = json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": obj{"content": antwort}}}})
	}))
	defer modell.Close()
	if c := p.ruf("POST", "/api/ki/frage", obj{"frage": "x"}, nil); c != 400 {
		t.Error("ohne Modell kein Fehler")
	}
	p.a.ki = neueKI(modell.URL+"/v1", "test", "")
	antwort = `{"suche":"monitor  rechnung"}`
	var d struct{ Suche string }
	p.ruf("POST", "/api/ki/frage", obj{"frage": "die Rechnung vom Monitor"}, &d)
	if d.Suche != "monitor rechnung" {
		t.Errorf("%q", d.Suche)
	}
	if strings.Contains(gesehen, "Technikladen") {
		t.Error("Mailinhalte gingen bei einer Suchfrage ans Modell")
	}
	// Das Modell nennt eine unbekannte Mail, einen unbekannten Ordner und eine echte Zuordnung.
	antwort = `{"zuordnung":[{"mail":9,"ordner":1},{"mail":1,"ordner":77},{"mail":1,"ordner":1},{"mail":1,"ordner":2}]}`
	m := p.eine("suppen")
	var v []Vorschlag
	p.ruf("POST", "/api/ki/sortieren", obj{"ids": []uint32{m.ID}}, &v)
	if len(v) != 1 || v[0].ID != m.ID {
		t.Errorf("%+v", v)
	}
	if p.eine("suppen").Ordner != m.Ordner {
		t.Error("ein Vorschlag hat schon verschoben")
	}
	if strings.Contains(gesehen, "Papierkorb") || strings.Contains(gesehen, "Spam") {
		t.Error("Papierkorb oder Spam als Ziel angeboten")
	}
}
