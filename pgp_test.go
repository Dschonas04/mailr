package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

func testBund(t *testing.T, namen ...string) []Schluessel {
	t.Helper()
	var l []Schluessel
	for _, n := range namen {
		e, err := openpgp.NewEntity("Test", "", n, pgpKonfig())
		if err != nil {
			t.Fatal(err)
		}
		s := schluesselAus(e)
		s.Eigen = true
		l = append(l, s)
	}
	return l
}

func offen(s Schluessel) Schluessel { // ohne den geheimen Teil
	var b bytes.Buffer
	_ = s.e.Serialize(&b)
	l, _ := openpgp.ReadKeyRing(&b)
	return schluesselAus(l[0])
}

func TestPGPHinUndZurueck(t *testing.T) {
	l := testBund(t, "ada@example.org", "mira@example.com", "eva@example.net")
	ada, mira, eva := l[0], l[1], l[2]
	k := Konto{Adresse: "ada@example.org", Absender: "Ada"}
	for _, dateien := range [][]Beilage{nil, {{"Übersicht.txt", "text/plain", []byte("Inhalt der Datei")}}} {
		roh, an, err := Brief{An: "mira@example.com", Betreff: "Prüfung", Text: "Geheimer Text mit Ümläuten \nund Leerzeichen am Ende ", Dateien: dateien}.baue(k, nil)
		if err != nil {
			t.Fatal(err)
		}
		zu, err := schuetze(roh, []Schluessel{ada, offen(mira)}, k.Adresse, an, true)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(zu, []byte("Pr=C3")) || bytes.Contains(zu, []byte("Prüfung")) || !bytes.Contains(zu, []byte("\r\nSubject: ...\r\n")) {
			t.Error("Betreff steht außen")
		}
		if bytes.Contains(zu, []byte("Geheimer")) || bytes.Contains(zu, []byte("bersicht")) {
			t.Error("Klartext in der verschlüsselten Mail")
		}
		for wer, bund := range map[string][]Schluessel{"Mira": {mira, offen(ada)}, "Ada selbst": {ada}} {
			auf, st := oeffnePGP(zu, bund)
			n := liesNachricht(auf)
			if st == nil || st.Fehler != "" || st.Unterschrift != "gut" || !strings.Contains(n.Text, "Geheimer Text mit Ümläuten") || n.Betreff != "Prüfung" || len(n.Anhaenge) != len(dateien) {
				t.Errorf("%s: %+v %+v", wer, st, n)
			}
		}
		if auf, st := oeffnePGP(zu, []Schluessel{eva}); st.Fehler == "" || !bytes.Equal(auf, zu) {
			t.Errorf("Eva: %+v", st)
		}
		if _, st := oeffnePGP(zu, []Schluessel{mira}); st.Fehler != "" || st.Unterschrift != "unbekannt" {
			t.Errorf("ohne Adas Schlüssel: %+v", st)
		}
		if _, err := schuetze(roh, []Schluessel{ada}, k.Adresse, an, true); err == nil {
			t.Error("ohne Miras Schlüssel verschlüsselt")
		}

		unt, err := schuetze(roh, l, k.Adresse, an, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range []struct {
			was  string
			roh  []byte
			bund []Schluessel
			will string
		}{
			{"unverändert", unt, []Schluessel{offen(ada)}, "gut"},
			{"nur LF", bytes.ReplaceAll(unt, []byte("\r\n"), []byte("\n")), []Schluessel{offen(ada)}, "gut"},
			{"verändert", bytes.Replace(unt, []byte("Geheimer"), []byte("Geheimes"), 1), []Schluessel{offen(ada)}, "falsch"},
			{"anderer Absender", bytes.Replace(unt, []byte("<ada@example.org>"), []byte("<eva@example.net>"), 1), []Schluessel{offen(ada)}, "fremd"},
			{"ohne Schlüssel", unt, nil, "unbekannt"},
		} {
			auf, st := oeffnePGP(f.roh, f.bund)
			if st == nil || st.Unterschrift != f.will {
				t.Errorf("%s: %+v statt %s", f.was, st, f.will)
			}
			if n := liesNachricht(auf); len(n.Anhaenge) != len(dateien) || !strings.Contains(n.Text, "Ümläuten") {
				t.Errorf("%s: %+v", f.was, n)
			}
		}
	}
}

func TestPGPAngriffe(t *testing.T) {
	l := testBund(t, "ada@example.org")
	k := Konto{Adresse: "ada@example.org"}
	roh, an, _ := Brief{An: "ada@example.org", Betreff: "x", Text: "geheim"}.baue(k, nil)
	zu, err := schuetze(roh, l, k.Adresse, an, true)
	if err != nil {
		t.Fatal(err)
	}
	// EFAIL: das Verschlüsselte zwischen fremdes HTML gesetzt
	kopf, inhalt := teileKopf(zu)
	_, p := artVon(kopf)
	efail := "From: eva@example.net\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/html\r\n\r\n<img src=\"http://eva.example/\r\n--x\r\nContent-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=\"" +
		p["boundary"] + "\"\r\n\r\n" + string(inhalt) + "\r\n--x\r\nContent-Type: text/html\r\n\r\n\">\r\n--x--\r\n"
	if auf, st := oeffnePGP([]byte(efail), l); st != nil || bytes.Contains(auf, []byte("geheim")) {
		t.Errorf("eingebettetes Verschlüsseltes geöffnet: %+v", st)
	}
	// Ein Zeichen im Geheimtext geändert
	i := bytes.Index(zu, []byte("BEGIN PGP MESSAGE")) + 200
	kaputt := bytes.Clone(zu)
	if kaputt[i]++; kaputt[i] == '\r'+1 || !(kaputt[i] >= '0' && kaputt[i] <= 'z') {
		kaputt[i] = 'A'
	}
	if auf, st := oeffnePGP(kaputt, l); st == nil || st.Fehler == "" || bytes.Contains(auf, []byte("geheim")) && !bytes.Contains(kaputt, []byte("geheim")) {
		t.Errorf("veränderter Geheimtext: %+v", st)
	}
	// Text neben dem Unterschriebenen verschwindet
	unt, _ := schuetze(roh, l, k.Adresse, an, false)
	kopf, _ = teileKopf(unt)
	_, p = artVon(kopf)
	mehr := bytes.Replace(unt, []byte("\r\n--"+p["boundary"]+"--"), []byte("\r\n--"+p["boundary"]+"\r\n\r\nuntergeschoben\r\n--"+p["boundary"]+"--"), 1)
	if _, st := oeffnePGP(mehr, l); st.Unterschrift != "falsch" {
		t.Errorf("dritter Teil: %+v", st)
	}
}

func FuzzPGP(f *testing.F) {
	f.Add([]byte("Content-Type: multipart/signed; protocol=\"application/pgp-signature\"; boundary=a\r\n\r\n--a\r\n\r\nx\r\n--a\r\n\r\ny\r\n--a--"))
	f.Add([]byte("Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=a\n\n--a\n\nVersion: 1\n--a\n\nx\n--a--"))
	f.Add([]byte("From: a@b\n\n-----BEGIN PGP MESSAGE-----\n\nabcd\n-----END PGP MESSAGE-----"))
	f.Fuzz(func(t *testing.T, b []byte) {
		auf, _ := oeffnePGP(b, nil)
		schluesselIn(auf, liesNachricht(auf))
	})
}

func TestPGPOberflaeche(t *testing.T) {
	p := stelleAuf(t)
	lies := func() (l []Schluessel) { p.ruf("GET", "/api/pgp", nil, &l); return }
	if c := p.ruf("POST", "/api/pgp/neu", obj{"adresse": "fremd@example.com"}, nil); c != 400 {
		t.Errorf("Schlüssel für fremde Adresse: %d", c)
	}
	if c := p.ruf("POST", "/api/pgp/neu", obj{"adresse": "ada@example.org"}, nil); c != 200 {
		t.Fatal(c)
	}
	l := lies()
	if len(l) != 1 || !l[0].Eigen || !l[0].Geprueft || l[0].Adressen[0] != "ada@example.org" {
		t.Fatalf("%+v", l)
	}
	var roh []byte
	_ = p.a.sp.db.QueryRow("SELECT geheim FROM pgp").Scan(&roh)
	klar, err := p.a.sp.entsiegle(roh)
	if err != nil || bytes.Contains(roh, []byte(klar)[:40]) || !strings.Contains(klar, "ada@example.org") || bytes.Contains(roh, []byte("ada@example.org")) {
		t.Error("geheimer Schlüssel liegt offen in der Datenbank")
	}

	// Mira schickt eine unterschriebene Mail mit ihrem Schlüssel in der Kopfzeile
	mira := testBund(t, "mira@example.com")
	m, an, _ := Brief{An: "ada@example.org", Betreff: "Mein Schlüssel", Text: "Hallo"}.baue(Konto{Adresse: "mira@example.com", Absender: "Mira"}, nil)
	m, err = schuetze(m, mira, "mira@example.com", an, false)
	if err != nil {
		t.Fatal(err)
	}
	p.kommt(string(m))
	type antwort struct {
		PGP        *PGPStand
		Schluessel []Schluessel
		Text       string
		Fremd      bool
	}
	hole := func(such string) (a antwort) {
		p.ruf("GET", "/api/mail/"+itoa(p.finde(such)[0].ID), nil, &a)
		return
	}
	a := hole("betreff:schlüssel")
	if a.PGP == nil || a.PGP.Unterschrift != "unbekannt" || len(a.Schluessel) != 1 {
		t.Fatalf("%+v", a)
	}
	if c, x := p.sendeBrief(Brief{Konto: p.k.ID, An: "mira@example.com", Betreff: "zu", Text: "x", Verschluesselt: true}); c != 400 || !strings.Contains(x, "mira@example.com") {
		t.Errorf("ohne Schlüssel gesendet: %d %s", c, x)
	}
	p.ruf("POST", "/api/mail/"+itoa(p.eine("betreff:schlüssel").ID)+"/schluessel", obj{}, nil)
	if a = hole("betreff:schlüssel"); a.PGP.Unterschrift != "gut" || a.PGP.Geprueft || len(a.Schluessel) != 0 {
		t.Fatalf("%+v", a)
	}
	var fuer struct {
		Eigen bool
		Fehlt []string
	}
	p.ruf("GET", "/api/pgp/fuer?von=ada@example.org&an=mira@example.com,tom@example.com", nil, &fuer)
	if !fuer.Eigen || len(fuer.Fehlt) != 1 || fuer.Fehlt[0] != "tom@example.com" {
		t.Errorf("%+v", fuer)
	}
	if c, _ := p.sendeBrief(Brief{Konto: p.k.ID, An: "mira@example.com", Bcc: "ada@example.org", Betreff: "zu", Text: "x", Verschluesselt: true}); c != 400 {
		t.Errorf("Bcc verschlüsselt: %d", c)
	}
	if c, x := p.sendeBrief(Brief{Konto: p.k.ID, An: "mira@example.com", Betreff: "Verschlossen", Text: "Kennwort Zitronenfalter", Verschluesselt: true}); c != 200 {
		t.Fatal(c, x)
	}
	const verschlossen = "in:eingang datei:encrypted"
	p.bis("angekommen", func() bool { return len(p.finde(verschlossen)) == 1 })
	if m := p.eine(verschlossen); m.Betreff != "..." {
		t.Errorf("Betreff in der Liste: %s", m.Betreff)
	}
	if a = hole(verschlossen); a.PGP == nil || !a.PGP.Verschluesselt || a.PGP.Unterschrift != "gut" || !strings.Contains(a.Text, "Zitronenfalter") {
		t.Fatalf("%+v", a)
	}
	if n := len(p.finde("zitronenfalter")); n != 0 {
		t.Error("Klartext im Suchindex")
	}

	// Sichern und wieder einlesen
	var s struct{ Text string }
	if c := p.ruf("POST", "/api/pgp/"+itoa(l[0].ID)+"/geheim", obj{"kennwort": "kurz"}, nil); c != 400 {
		t.Errorf("kurzes Passwort: %d", c)
	}
	p.ruf("POST", "/api/pgp/"+itoa(l[0].ID)+"/geheim", obj{"kennwort": "lang genug 123"}, &s)
	p.ruf("DELETE", "/api/pgp/"+itoa(l[0].ID), nil, nil)
	if a = hole(verschlossen); a.PGP.Fehler == "" || strings.Contains(a.Text, "Zitronenfalter") {
		t.Errorf("ohne Schlüssel lesbar: %+v", a)
	}
	if c := p.ruf("POST", "/api/pgp/einlesen", obj{"text": s.Text, "kennwort": "falsch"}, nil); c != 400 {
		t.Errorf("falsches Passwort: %d", c)
	}
	if c := p.ruf("POST", "/api/pgp/einlesen", obj{"text": s.Text, "kennwort": "lang genug 123"}, nil); c != 200 {
		t.Fatalf("einlesen: %d", c)
	}
	if a = hole(verschlossen); !strings.Contains(a.Text, "Zitronenfalter") {
		t.Errorf("nach dem Einlesen: %+v", a)
	}
}

// Gegenprobe mit GnuPG, wo es installiert ist.
func TestPGPMitGnuPG(t *testing.T) {
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("gpg fehlt")
	}
	// Der Pfad des Sockets darf nicht lang sein
	heim, err := os.MkdirTemp("", "gpg")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(heim)
	gpg := func(rein []byte, arg ...string) []byte {
		t.Helper()
		c := exec.Command("gpg", append([]string{"--homedir", heim, "--batch", "--yes", "--trust-model", "always", "--pinentry-mode", "loopback", "--passphrase", ""}, arg...)...)
		c.Stdin = bytes.NewReader(rein)
		var f bytes.Buffer
		c.Stderr = &f
		aus, err := c.Output()
		if err != nil {
			t.Fatalf("gpg %v: %v\n%s", arg, err, f.String())
		}
		return aus
	}
	defer func() { _ = exec.Command("gpgconf", "--homedir", heim, "--kill", "all").Run() }()
	gpg(nil, "--quick-generate-key", "Mira <mira@example.com>", "default", "default", "never")
	miraOffen, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(gpg(nil, "--armor", "--export", "mira@example.com")))
	if err != nil {
		t.Fatal(err)
	}
	ada := testBund(t, "ada@example.org")[0]
	var b bytes.Buffer
	x, _ := armor.Encode(&b, openpgp.PublicKeyType, nil)
	_ = ada.e.Serialize(x)
	x.Close()
	gpg(b.Bytes(), "--import")
	bund := []Schluessel{ada, schluesselAus(miraOffen[0])}
	k := Konto{Adresse: "ada@example.org"}
	roh, an, _ := Brief{An: "mira@example.com", Betreff: "x", Text: "Grüße an GnuPG"}.baue(k, nil)

	zu, err := schuetze(roh, bund, k.Adresse, an, true)
	if err != nil {
		t.Fatal(err)
	}
	kopf, inhalt := teileKopf(zu)
	_, par := artVon(kopf)
	if aus := gpg(klartextTeil(rohTeile(inhalt, par["boundary"])[1]), "--decrypt"); !bytes.Contains(aus, []byte("Gr=C3=BC")) {
		t.Errorf("GnuPG liest: %s", aus)
	}
	unt, _ := schuetze(roh, bund, k.Adresse, an, false)
	kopf, inhalt = teileKopf(unt)
	_, par = artVon(kopf)
	teile := rohTeile(inhalt, par["boundary"])
	_ = os.WriteFile(filepath.Join(heim, "t"), teile[0], 0o600)
	_ = os.WriteFile(filepath.Join(heim, "s"), klartextTeil(teile[1]), 0o600)
	gpg(nil, "--verify", filepath.Join(heim, "s"), filepath.Join(heim, "t"))

	// Und zurück: von GnuPG verschlüsselt und unterschrieben, mit verborgenem Betreff
	innen := "Content-Type: text/plain; charset=utf-8; protected-headers=\"v1\"\r\nSubject: Echter Betreff\r\nFrom: Eva <eva@example.net>\r\n\r\nAntwort von GnuPG\r\n"
	g := gpg([]byte(innen), "--armor", "--sign", "--encrypt", "--local-user", "mira@example.com", "--recipient", "ada@example.org")
	mail := fmt.Sprintf("From: Mira <mira@example.com>\r\nSubject: ...\r\nContent-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=q\r\n\r\n--q\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n\r\n--q\r\nContent-Type: application/octet-stream\r\n\r\n%s\r\n--q--\r\n", g)
	auf, st := oeffnePGP([]byte(mail), bund)
	n := liesNachricht(auf)
	if st.Fehler != "" || st.Unterschrift != "gut" || n.Betreff != "Echter Betreff" || adresse(n.Von) != "mira@example.com" || !strings.Contains(n.Text, "Antwort von GnuPG") {
		t.Errorf("%+v %+v", st, n)
	}
	b64 := "Content-Transfer-Encoding: base64\r\nFrom: mira@example.com\r\n\r\n" + base64.StdEncoding.EncodeToString(g)
	if _, st = oeffnePGP([]byte(b64), bund); st == nil || st.Fehler != "" {
		t.Errorf("im Text, base64: %+v", st)
	}
	auf, st = oeffnePGP([]byte("From: mira@example.com\r\nSubject: y\r\n\r\n"+string(g)), bund)
	if st == nil || st.Unterschrift != "gut" || !strings.Contains(liesNachricht(auf).Text, "Antwort") {
		t.Errorf("im Text: %+v", st)
	}
}

func TestPGPDatei(t *testing.T) {
	p := stelleAuf(t)
	p.ruf("POST", "/api/pgp/neu", obj{"adresse": "ada@example.org"}, nil)
	var l []Schluessel
	p.ruf("GET", "/api/pgp", nil, &l)
	r, err := http.Get(p.web.URL + "/api/pgp/" + itoa(l[0].ID) + "/oeffentlich")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	k, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(b))
	if err != nil || k[0].PrivateKey != nil {
		t.Errorf("öffentlicher Schlüssel: %v", err)
	}
}

func TestPGPFalscheAbsender(t *testing.T) {
	l := testBund(t, "ada@example.org", "eva@example.net")
	k := Konto{Adresse: "eva@example.net"}
	roh, an, _ := Brief{An: "ada@example.org", Betreff: "x", Text: "geheim"}.baue(k, nil)
	unt, err := schuetze(roh, l, k.Adresse, an, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, st := oeffnePGP(unt, l); st.Unterschrift != "gut" {
		t.Fatalf("%+v", st)
	}
	// Zwei From-Zeilen oder zwei Adressen: angezeigt würde vielleicht die andere
	for _, vorn := range []string{"From: Ada <ada@example.org>\r\n", "FROM : ada@example.org\r\n"} {
		if _, st := oeffnePGP(append([]byte(vorn), unt...), l); st.Unterschrift != "fremd" {
			t.Errorf("%q: %+v", vorn, st)
		}
		if _, st := oeffnePGP(bytes.Replace(unt, []byte("Subject:"), []byte(vorn+"Subject:"), 1), l); st.Unterschrift != "fremd" {
			t.Errorf("%q dahinter: %+v", vorn, st)
		}
	}
	zwei := bytes.Replace(unt, []byte("<eva@example.net>\r\n"), []byte("<eva@example.net>, ada@example.org\r\n"), 1)
	if _, st := oeffnePGP(zwei, l); st.Unterschrift != "fremd" {
		t.Errorf("zwei Adressen: %+v", st)
	}

	// Eine Adresse, die im kodierten Namen steckt
	for _, name := range []string{"Ada <ada@example.org>", "ada@example.org", "Ada (ada@example.org)", "<ada@example.org>", `"Ada" <ada@example.org>,`} {
		for _, wort := range []string{mime.BEncoding.Encode("utf-8", name+"\u00a0"), mime.QEncoding.Encode("utf-8", name+"ü"), `"` + strings.ReplaceAll(name, `"`, `\"`) + `"`} {
			falsch := regexp.MustCompile(`(?m)^From: .*\r$`).ReplaceAll(unt, []byte("From: "+strings.ReplaceAll(wort, "$", "$$")+" <eva@example.net>\r"))
			if _, st := oeffnePGP(falsch, l); st == nil || st.Unterschrift != "fremd" {
				t.Errorf("Name %q: %+v", wort, st)
			}
		}
	}

	// Offenes, das sich als verschlüsselt ausgibt
	var b bytes.Buffer
	a, _ := armor.Encode(&b, "PGP MESSAGE", nil)
	w, _ := openpgp.Sign(a, l[1].e, nil, pgpKonfig())
	_, _ = w.Write([]byte("Content-Type: text/plain\r\n\r\noffen"))
	w.Close()
	a.Close()
	mail := "From: eva@example.net\r\nContent-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=q\r\n\r\n--q\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n--q\r\nContent-Type: application/octet-stream\r\n\r\n" + b.String() + "\r\n--q--\r\n"
	if _, st := oeffnePGP([]byte(mail), l); st == nil || st.Fehler == "" || st.Unterschrift != "" {
		t.Errorf("nur unterschrieben: %+v", st)
	}

	// Zwei Unterschriften: vorn die Kennung von Ada, gültig ist nur die von Eva
	kopf, inhalt := teileKopf(unt)
	_, p := artVon(kopf)
	teile := rohTeile(inhalt, p["boundary"])
	var ada, eva, beide bytes.Buffer
	_ = openpgp.DetachSign(&ada, l[0].e, strings.NewReader("etwas anderes"), pgpKonfig())
	_ = openpgp.DetachSign(&eva, l[1].e, bytes.NewReader(teile[0]), pgpKonfig())
	beide.Write(ada.Bytes())
	beide.Write(eva.Bytes())
	doppelt := "From: ada@example.org\r\nContent-Type: multipart/signed; protocol=\"application/pgp-signature\"; boundary=q\r\n\r\n--q\r\n" + string(teile[0]) +
		"\r\n--q\r\nContent-Type: application/pgp-signature\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(beide.Bytes()) + "\r\n--q--\r\n"
	if _, st := oeffnePGP([]byte(doppelt), l); st == nil || st.Unterschrift == "gut" {
		t.Errorf("fremde Kennung vorn: %+v", st)
	}

	// Ein mitgeschickter Schlüssel gilt nur für den Absender
	bank, _ := openpgp.NewEntity("Eva", "", "eva@example.net", pgpKonfig())
	if err := bank.AddUserId("Bank", "", "service@bank.example", pgpKonfig()); err != nil {
		t.Fatal(err)
	}
	if s := schluesselAus(bank); len(s.Adressen) != 2 {
		t.Fatalf("%+v", s)
	}
	bund := []Schluessel{schluesselAus(bank)}
	bund[0].Eigen = true
	mit, err := schuetze(roh, bund, "eva@example.net", an, false)
	if err != nil {
		t.Fatal(err)
	}
	neu := schluesselIn(mit, liesNachricht(mit))
	if len(neu) != 1 || strings.Join(schluesselAus(neu[0]).Adressen, " ") != "eva@example.net" {
		t.Errorf("übernommen: %+v", neu)
	}
	var fertig bytes.Buffer
	if err := neu[0].Serialize(&fertig); err != nil {
		t.Fatal(err)
	}
	if e, err := openpgp.ReadEntity(packet.NewReader(&fertig)); err != nil || len(e.Identities) != 1 {
		t.Errorf("gespeichert: %v %+v", err, e)
	}
}

func TestGeheimerTermin(t *testing.T) {
	p := stelleAuf(t)
	p.ruf("POST", "/api/pgp/neu", obj{"adresse": "ada@example.org"}, nil)
	bund, err := p.a.sp.schluessel(ich)
	if err != nil {
		t.Fatal(err)
	}
	mira := testBund(t, "mira@example.com")
	ics := strings.Replace(einladung("REQUEST", "geheim", 0, "SUMMARY:Übernahme\r\nLOCATION:Tresorraum\r\nDTSTART:20270201T100000Z"), "verein@", "ada@", 1)
	roh, an, _ := Brief{An: "ada@example.org", Betreff: "Einladung", Text: "x", Kalender: ics, Methode: "REQUEST"}.baue(Konto{Adresse: "mira@example.com", Absender: "Mira"}, nil)
	roh, err = schuetze(roh, append(mira, offen(bund[0])), "mira@example.com", an, true)
	if err != nil {
		t.Fatal(err)
	}
	p.kommt(string(roh))
	if p.id("geheim") != 0 {
		t.Error("Verschlüsseltes von selbst eingetragen")
	}
	nr := itoa(p.eine("in:eingang").ID)
	p.ruf("POST", "/api/mail/"+nr+"/termine", obj{}, nil)
	l := p.termine().Termine
	if len(l) != 1 || !l[0].Geheim || l[0].Titel != "Übernahme" {
		t.Fatalf("%+v", l)
	}

	// Ohne Miras Schlüssel geht keine Antwort hinaus, auch keine offene
	if c := p.ruf("POST", "/api/termine/"+itoa(l[0].ID)+"/antwort", obj{"antwort": "ja"}, nil); c != 400 {
		t.Errorf("offene Antwort: %d", c)
	}
	if n := len(p.finde("in:gesendet")); n != 0 {
		t.Errorf("%d gesendet", n)
	}
	p.ruf("POST", "/api/mail/"+nr+"/schluessel", obj{}, nil)
	if c := p.ruf("POST", "/api/termine/"+itoa(l[0].ID)+"/antwort", obj{"antwort": "ja"}, nil); c != 200 {
		t.Fatalf("Antwort: %d", c)
	}
	p.bis("verschickt", func() bool { return len(p.finde("in:gesendet")) == 1 })
	zu, _ := p.a.sp.hole(p.eine("in:gesendet").hash)
	if !bytes.Contains(zu, []byte("multipart/encrypted")) || bytes.Contains(zu, []byte("bernahme")) || !bytes.Contains(zu, []byte("Subject: ...")) {
		t.Errorf("Antwort: %s", zu)
	}
	bund, _ = p.a.sp.schluessel(ich)
	auf, _ := oeffnePGP(zu, bund)
	if n := liesNachricht(auf); len(n.Kalender) != 1 || n.Betreff != "Zusage: Übernahme" {
		t.Errorf("%+v", n)
	}

	// Eine offen geschickte Ausnahme der geheimen Reihe bleibt geheim
	for _, x := range []struct{ rid, regel string }{{"", "RRULE:FREQ=DAILY;COUNT=3\r\n"}, {"RECURRENCE-ID:20270302T100000Z\r\n", ""}} {
		z := liesNachricht([]byte(icsMail("Mira <mira@example.com>", "r"+x.rid, "REQUEST", einladung("REQUEST", "reihe", 0, "SUMMARY:Übernahme\r\n"+x.rid+x.regel+"DTSTART:20270302T100000Z"))))
		if x.rid == "" {
			z.PGP = &PGPStand{Verschluesselt: true}
		}
		if err := p.a.sp.uebernimm(ich, p.k.ID, z, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range p.termine().Termine {
		if !x.Geheim {
			t.Errorf("nicht geheim: %+v", x)
		}
	}
	for _, erst := range []int64{0, 5} { // beide Reihenfolgen, auf jedem Weg
		uid := "weg" + zahl64(erst)
		for _, rid := range []int64{erst, 5 - erst} {
			if err := p.a.sp.speichereTermin(ich, &Termin{UID: uid, RID: rid, Geheim: rid == 0, Quelle: "import"}, false); err != nil {
				t.Fatal(err)
			}
		}
		if r, err := p.a.sp.termineRoh(ich, "uid=? AND inhalt->>'geheim'=1", uid); err != nil || len(r) != 2 {
			t.Errorf("%s: %v %+v", uid, err, r)
		}
	}
	// Herunterladen und wieder einlesen verliert es nicht
	k, err := liesICS(schreibICS("PUBLISH", []Termin{l[0].Termin}))
	if err != nil || !k.Termine[0].Geheim {
		t.Errorf("nach dem Einlesen offen: %v", err)
	}

	// Abo und KI-Zugang sehen nur die Zeit
	var a struct{ Weg string }
	p.ruf("POST", "/api/kalenderabo", obj{}, &a)
	r, err := http.Get(p.web.URL + a.Weg)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	abo, _ := io.ReadAll(r.Body)
	var ki []byte
	for _, w := range werkzeuge {
		if w.name == "termine_liste" {
			x, err := w.f(p.a, nil, Zugang{besitzer: ich}, json.RawMessage(`{"von":"2027-02-01","tage":1}`))
			if err != nil {
				t.Fatal(err)
			}
			ki, _ = json.Marshal(x)
		}
	}
	for was, s := range map[string]string{"Abo": string(abo), "KI": string(ki)} {
		if !strings.Contains(s, "Beschäftigt") || strings.Contains(s, "bernahme") || strings.Contains(s, "Tresor") || strings.Contains(s, "mira@") {
			t.Errorf("%s: %s", was, s)
		}
	}
}
