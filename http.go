package main

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"mailr/suche"

	"github.com/Dschonas04/baukasten/sso"
	"github.com/Dschonas04/baukasten/web"
)

//go:embed web
var webDateien embed.FS

type Vorlagen struct{ web.Vorlagen }

// Daten ist, was jede Seite bekommt.
type Daten struct {
	App, Titel, Nav, Hinweis, Fehler string
	Nutzer                           sso.SSONutzer
	KI, Lokal                        bool
	Version                          string
}

func (a *App) wege() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", web.Gesund)
	m.HandleFunc("GET /favicon.svg", web.Logo(webDateien))
	m.HandleFunc("GET /favicon.ico", web.Logo(webDateien))
	m.Handle("GET /statisch/", web.Statisch(webDateien))
	m.HandleFunc("/mcp", a.mcp)
	a.sso.Wege(m, nil)

	seite := func(name, titel string) func(http.ResponseWriter, *http.Request, string) {
		return func(w http.ResponseWriter, r *http.Request, _ string) {
			n, _ := a.sso.Wer(r)
			a.v.Ausgeben(w, name, Daten{App: "Mailr", Titel: titel, Nav: name, Nutzer: n, KI: a.ki != nil, Lokal: a.lokal, Version: version})
		}
	}
	m.HandleFunc("GET /{$}", a.fuer(seite("post", "")))
	m.HandleFunc("GET /einstellungen", a.fuer(seite("einstellungen", "Einstellungen")))

	m.HandleFunc("GET /api/ordner", a.fuer(a.apiOrdner))
	m.HandleFunc("GET /api/suche", a.fuer(a.apiSuche))
	m.HandleFunc("GET /zahlen", a.fuer(seite("zahlen", "In Zahlen")))
	m.HandleFunc("GET /api/zahlen", a.fuer(a.apiZahlen))
	m.HandleFunc("GET /kalender", a.fuer(seite("kalender", "Kalender")))
	m.HandleFunc("GET /abo/{datei}", a.abo)
	m.HandleFunc("GET /api/termine", a.fuer(a.apiTermine))
	m.HandleFunc("GET /api/termine/kalender.ics", a.fuer(a.apiTermineDatei))
	m.HandleFunc("POST /api/termine", a.fuer(a.apiTerminSpeichern))
	m.HandleFunc("POST /api/termine/einlesen", a.fuer(a.apiTermineEinlesen))
	m.HandleFunc("POST /api/termine/{id}/antwort", a.fuer(a.apiTerminAntwort))
	m.HandleFunc("DELETE /api/termine/{id}", a.fuer(a.apiTerminWeg))
	m.HandleFunc("GET /api/kalenderabo", a.fuer(a.apiAbo))
	m.HandleFunc("POST /api/kalenderabo", a.fuer(a.apiAboNeu))
	m.HandleFunc("DELETE /api/kalenderabo", a.fuer(a.apiAboWeg))
	m.HandleFunc("POST /api/mail/{id}/termine", a.fuer(a.apiMailTermine))
	m.HandleFunc("GET /api/pgp", a.fuer(a.apiPGP))
	m.HandleFunc("GET /api/pgp/fuer", a.fuer(a.apiPGPFuer))
	m.HandleFunc("POST /api/pgp/neu", a.fuer(a.apiPGPNeu))
	m.HandleFunc("POST /api/pgp/einlesen", a.fuer(a.apiPGPEinlesen))
	m.HandleFunc("GET /api/pgp/{id}/oeffentlich", a.fuer(a.apiPGPOeffentlich))
	m.HandleFunc("POST /api/pgp/{id}/geheim", a.fuer(a.apiPGPGeheim))
	m.HandleFunc("POST /api/pgp/{id}/geprueft", a.fuer(a.apiPGPGeprueft))
	m.HandleFunc("DELETE /api/pgp/{id}", a.fuer(a.apiPGPWeg))
	m.HandleFunc("POST /api/mail/{id}/schluessel", a.fuer(a.apiMailSchluessel))
	m.HandleFunc("GET /api/kontakte", a.fuer(a.apiKontakte))
	m.HandleFunc("GET /api/ereignisse", a.fuer(a.apiEreignisse))
	m.HandleFunc("GET /api/mail/{id}", a.fuer(a.apiMail))
	m.HandleFunc("GET /api/mail/{id}/html", a.fuer(a.apiHTML))
	m.HandleFunc("GET /api/mail/{id}/quelle", a.fuer(a.apiQuelle))
	m.HandleFunc("GET /api/mail/{id}/anhang/{nr}", a.fuer(a.apiAnhang))
	m.HandleFunc("POST /api/aktion", a.fuer(a.apiAktion))
	m.HandleFunc("POST /api/abrufen", a.fuer(a.apiAbrufen))
	m.HandleFunc("POST /api/senden", a.fuer(a.apiSenden))
	m.HandleFunc("GET /api/entwuerfe", a.fuer(a.apiEntwuerfe))
	m.HandleFunc("POST /api/entwuerfe/{id}", a.fuer(a.apiEntwurf))
	m.HandleFunc("DELETE /api/entwuerfe/{id}", a.fuer(a.apiEntwurfWeg))
	m.HandleFunc("GET /api/konten", a.fuer(a.apiKonten))
	m.HandleFunc("GET /api/konten/vorschlag", a.fuer(a.apiVorschlag))
	m.HandleFunc("POST /api/konten", a.fuer(a.apiKontoSpeichern))
	m.HandleFunc("DELETE /api/konten/{id}", a.fuer(a.apiKontoWeg))
	m.HandleFunc("GET /api/regeln", a.fuer(a.apiRegeln))
	m.HandleFunc("POST /api/regeln", a.fuer(a.apiRegelSpeichern))
	m.HandleFunc("POST /api/regeln/{id}/anwenden", a.fuer(a.apiRegelAnwenden))
	m.HandleFunc("DELETE /api/regeln/{id}", a.fuer(a.apiRegelWeg))
	m.HandleFunc("GET /api/zugaenge", a.fuer(a.apiZugaenge))
	m.HandleFunc("POST /api/zugaenge", a.fuer(a.apiZugangNeu))
	m.HandleFunc("DELETE /api/zugaenge/{id}", a.fuer(a.apiZugangWeg))
	m.HandleFunc("POST /api/ki/frage", a.fuer(a.apiKIFrage))
	m.HandleFunc("POST /api/ki/sortieren", a.fuer(a.apiKISortieren))
	return web.Sicherheitskopf(web.NurAngemeldet(a.sso, m))
}

type behandlung func(w http.ResponseWriter, r *http.Request, besitzer string)

// fuer ermittelt, wem die Anfrage gehört. Ändern darf nur die eigene Seite:
// gleiche Herkunft und eine Kopfzeile, die fremde Formulare nicht setzen können.
func (a *App) fuer(h behandlung) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, ok := a.sso.Wer(r)
		besitzer := n.Kennung
		if !ok && a.sso.Notaus() {
			besitzer, ok = "lokal", true
		}
		if !ok || besitzer == "" {
			web.AlsJSON(w, http.StatusUnauthorized, map[string]string{"fehler": "Bitte neu anmelden"})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && (!sso.GleicheHerkunft(r) || r.Header.Get("X-Mailr") != "1") {
			web.AlsJSON(w, http.StatusForbidden, map[string]string{"fehler": "Anfrage von fremder Seite abgelehnt"})
			return
		}
		if r.URL.Path == "/" {
			a.besuch(besitzer)
		}
		h(w, r, besitzer)
	}
}

func fehler(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	text := err.Error()
	if nichtDa(err) {
		code, text = http.StatusNotFound, "Nicht gefunden, vielleicht wurde es inzwischen verschoben oder gelöscht"
	}
	web.AlsJSON(w, code, map[string]string{"fehler": text})
}

// gib antwortet mit v oder mit dem Fehler.
func gib(w http.ResponseWriter, v any, err error) {
	if err != nil {
		fehler(w, err)
		return
	}
	web.AlsJSON(w, http.StatusOK, v)
}

func rein(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(v); err != nil {
		fehler(w, errors.New("Die Anfrage ist unvollständig"))
		return false
	}
	return true
}

func nummer(r *http.Request, name string) uint32 {
	return zahl32(r.PathValue(name))
}

// zahl32 liest eine Nummer; Unlesbares und zu Großes gibt 0, die es nie gibt.
func zahl32(s string) uint32 {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func (a *App) apiOrdner(w http.ResponseWriter, _ *http.Request, b string) {
	konten, err := a.sp.konten("besitzer=?", b)
	if err != nil {
		fehler(w, err)
		return
	}
	type konto struct {
		ID       uint32 `json:"id"`
		Name     string `json:"name"`
		Adresse  string `json:"adresse"`
		Signatur string `json:"signatur"`
		// Absender sind alle Adressen, von denen aus man schreiben kann.
		Absender []string `json:"absender"`
		Stand    Zustand  `json:"stand"`
	}
	aus := []konto{}
	for _, k := range konten {
		absender := []string{k.Adresse}
		if l, err := k.absender(); err == nil {
			for _, x := range l[1:] {
				absender = append(absender, x.Address)
			}
		}
		aus = append(aus, konto{k.ID, k.Name, k.Adresse, k.Signatur, absender, a.ab.Zustand(k.ID)})
	}
	ordner, err := a.sp.ordner("k.besitzer=?", b)
	if err != nil {
		fehler(w, err)
		return
	}
	var entwuerfe int
	err = a.sp.db.QueryRow("SELECT COUNT(*) FROM entwuerfe WHERE besitzer=?", b).Scan(&entwuerfe)
	gib(w, obj{"konten": aus, "ordner": ordner, "entwuerfe": entwuerfe}, err)
}

func (a *App) apiSuche(w http.ResponseWriter, r *http.Request, b string) {
	q := r.URL.Query()
	zahl := func(n string) int { z, _ := strconv.Atoi(q.Get(n)); return z }
	f, err := a.suche(b, Suchwunsch{Zeile: q.Get("q"), Ordner: zahl32(q.Get("ordner")), Ab: zahl("ab"), Anzahl: max(1, zahl("anzahl")), Relevanz: q.Get("sort") == "relevanz"})
	gib(w, f, err)
}

func (a *App) strang(besitzer string, m Mail) ([]Mail, error) {
	ids, err := a.sp.ids(`SELECT MIN(m.id) FROM mails m JOIN konten k ON k.id=m.konto JOIN ordner o ON o.id=m.ordner
		WHERE k.besitzer=? AND m.strang=? AND (o.rolle NOT IN ('papierkorb','spam') OR m.id=?) GROUP BY m.gruppe ORDER BY MIN(m.datum), MIN(m.id) LIMIT 200`,
		besitzer, m.strang, m.ID)
	if err != nil {
		return nil, err
	}
	return a.sp.mails(besitzer, ids)
}

func (a *App) lade(besitzer string, id uint32) (Mail, []byte, Nachricht, error) {
	m, err := a.sp.mail(besitzer, id)
	if err != nil {
		return m, nil, Nachricht{}, err
	}
	roh, err := a.sp.hole(m.hash)
	if err != nil {
		return m, nil, Nachricht{}, err
	}
	l, err := a.sp.schluessel(besitzer)
	if err != nil {
		return m, nil, Nachricht{}, err
	}
	roh, st := oeffnePGP(roh, l)
	n := liesNachricht(roh)
	if n.PGP = st; st != nil && st.Verschluesselt && st.Fehler == "" {
		m.Betreff = n.Betreff // Thunderbird verschlüsselt auch den Betreff
	}
	return m, roh, n, nil
}

func (a *App) apiMail(w http.ResponseWriter, r *http.Request, b string) {
	m, roh, n, err := a.lade(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	strang, err := a.strang(b, m)
	if err != nil {
		fehler(w, err)
		return
	}
	type kurz struct {
		ID       uint32 `json:"id"`
		Datum    int64  `json:"datum"`
		Absender string `json:"absender"`
		Text     string `json:"text"`
	}
	gespraech := []kurz{}
	for _, x := range strang {
		gespraech = append(gespraech, kurz{x.ID, x.Datum, anzeigename(x.Von), kuerze(strings.Join(strings.Fields(x.text[:min(len(x.text), 400)]), " "), 90)})
	}
	fremd, zaehlpixel := false, 0
	if n.HTML != "" {
		zaehlpixel = zaehlpixelIn(n.HTML)
		_, fremd = saeubereHTML(n.HTML, func(string) string { return "" })
	}
	anhaenge := []Anhang{}
	for _, x := range n.Anhaenge {
		// Bilder, die im HTML stehen, nicht noch einmal aufführen
		if x.Kennung == "" || !strings.HasPrefix(x.Typ, "image/") || !strings.Contains(n.HTML, "cid:"+x.Kennung) {
			anhaenge = append(anhaenge, x)
		}
	}
	if n.PGP != nil && n.PGP.Verschluesselt {
		fremd = false // Bilder von draußen bleiben ganz weg, siehe apiHTML
	}
	bund, err := a.sp.schluessel(b)
	if err != nil {
		fehler(w, err)
		return
	}
	neue, anders := neueSchluessel(roh, n, bund)
	antwortAn := n.AntwortAn
	if antwortAn == "" {
		antwortAn = n.Von
	}
	termine, err := a.termineDerMail(b, n)
	if err != nil {
		fehler(w, err)
		return
	}
	var erkannt *Datumsfund
	if len(n.Kalender) == 0 && n.Abmelden == "" && !a.vonMir(b, m.Von) {
		erkannt = erkenneTermin(n.Text, time.Unix(m.Datum, 0))
	}
	gib(w, obj{"pgp": n.PGP, "schluessel": neue, "schluesselAnders": anders, "kennung": n.Kennung, "termine": termine, "erkannt": erkannt, "mail": m, "absender": anzeigename(m.Von), "adresse": adresse(m.Von), "text": n.Text, "html": n.HTML != "", "fremd": fremd,
		"anhaenge": anhaenge, "gespraech": gespraech, "antwortAn": antwortAn, "abmelden": n.Abmelden, "zaehlpixel": zaehlpixel}, nil)
}

// apiHTML liefert das HTML einer Mail für den abgeschotteten Rahmen. Skripte
// sind doppelt gesperrt (sandbox und CSP), Bilder von fremden Servern lädt der
// Browser nur nach dem Klick: sie verraten dem Absender, dass gelesen wurde.
func (a *App) apiHTML(w http.ResponseWriter, r *http.Request, b string) {
	_, roh, n, err := a.lade(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	s, _ := htmlMitBildern(roh, n)
	bilder := "data:"
	// In entschlüsselten Mails könnte eine Bildadresse den Klartext hinaustragen.
	if r.URL.Query().Get("bilder") == "1" && (n.PGP == nil || !n.PGP.Verschluesselt) {
		bilder = "data: https: http:"
	}
	k := w.Header()
	k.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src "+bilder+
		"; form-action 'none'; base-uri 'none'; frame-ancestors 'self'; sandbox allow-popups allow-popups-to-escape-sandbox")
	k.Set("Referrer-Policy", "no-referrer")
	k.Set("Cache-Control", "private, no-store")
	k.Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><style>html{background:#fff;color:#222}`+
		`body{margin:16px;font:14px/1.5 -apple-system,"Segoe UI",Helvetica,Arial,sans-serif;overflow-wrap:anywhere}img{max-width:100%;height:auto}</style>`+s)
}

func (a *App) apiQuelle(w http.ResponseWriter, r *http.Request, b string) {
	m, err := a.sp.mail(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	roh, err := a.sp.hole(m.hash)
	if err != nil {
		fehler(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(roh)
}

func (a *App) apiAnhang(w http.ResponseWriter, r *http.Request, b string) {
	_, roh, _, err := a.lade(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	an, inhalt, ok := holeAnhang(roh, int(nummer(r, "nr")))
	if !ok {
		fehler(w, errFehlt)
		return
	}
	// Immer als Download: ein HTML-Anhang darf nie als Seite von Mailr laufen.
	k := w.Header()
	k.Set("Content-Type", "application/octet-stream")
	k.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	k.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": an.Name}))
	k.Set("Content-Length", strconv.Itoa(len(inhalt)))
	_, _ = w.Write(inhalt)
}

func (a *App) apiAktion(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		IDs    []uint32 `json:"ids"`
		Art    string   `json:"art"`
		Ordner uint32   `json:"ordner"`
	}
	if !rein(w, r, &p) {
		return
	}
	if len(p.IDs) == 0 || len(p.IDs) > 1000 {
		fehler(w, errors.New("1 bis 1000 Mails auswählen"))
		return
	}
	var err error
	switch p.Art {
	case "gelesen", "ungelesen":
		err = a.ab.Markiere(b, p.IDs, suche.Gelesen, p.Art == "gelesen")
	case "stern", "ohnestern":
		err = a.ab.Markiere(b, p.IDs, suche.Markiert, p.Art == "stern")
	case "verschieben":
		var o Ordner
		if o, err = a.sp.einOrdner(b, p.Ordner); err == nil {
			err = a.ab.Verschiebe(b, p.IDs, o)
		}
	case Archiv, Papierkorb, Spam, Eingang:
		err = a.nachRolle(b, p.IDs, p.Art)
	case "loeschen":
		err = a.ab.Loesche(b, p.IDs)
	default:
		err = errors.New("Diese Aktion gibt es nicht")
	}
	gib(w, obj{"ok": true}, err)
}

func (a *App) apiAbrufen(w http.ResponseWriter, _ *http.Request, b string) {
	konten, err := a.sp.konten("besitzer=?", b)
	for _, k := range konten {
		a.ab.Anstossen(k.ID)
	}
	gib(w, obj{"ok": true}, err)
}

func (a *App) apiKontakte(w http.ResponseWriter, r *http.Request, b string) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	aus := []string{}
	if len(q) < 2 {
		gib(w, aus, nil)
		return
	}
	f, err := a.anfrage(b, "", 0)
	if err != nil {
		fehler(w, err)
		return
	}
	worte := suche.Worte(q)
	if len(worte) == 0 {
		gib(w, aus, nil)
		return
	}
	for _, wort := range worte {
		f.Klauseln = append(f.Klauseln, suche.Klausel{Alternativen: []suche.Wort{{Worte: []string{wort}, Feld: suche.Von | suche.An}}})
	}
	f.Anzahl = 200
	mails, err := a.sp.mails(b, a.sp.index.Suche(f).IDs)
	schon := map[string]bool{}
	for _, m := range mails {
		for _, feld := range []string{m.Von, m.An, m.Cc} {
			l, _ := leseAdressen(feld)
			for _, x := range l {
				klein := strings.ToLower(x.Address)
				if schon[klein] || strings.Contains(klein, "noreply") || strings.Contains(klein, "no-reply") {
					continue
				}
				passt := true
				text := strings.Join(suche.Worte(x.Name+" "+x.Address), " ")
				for _, wort := range worte {
					passt = passt && strings.Contains(" "+text, " "+wort)
				}
				if passt && len(aus) < 8 {
					schon[klein] = true
					s := x.Address
					if x.Name != "" {
						s = `"` + strings.NewReplacer(`"`, "", `\`, "").Replace(x.Name) + `" <` + x.Address + ">"
					}
					aus = append(aus, s)
				}
			}
		}
	}
	gib(w, aus, err)
}

func (a *App) apiEreignisse(w http.ResponseWriter, r *http.Request, b string) {
	c, ab := a.ver.an(b)
	defer ab()
	k := w.Header()
	k.Set("Content-Type", "text/event-stream")
	k.Set("Cache-Control", "no-store")
	k.Set("X-Accel-Buffering", "no")
	f := http.NewResponseController(w)
	_, _ = io.WriteString(w, "retry: 5000\n\n")
	_ = f.Flush()
	puls := time.NewTicker(25 * time.Second)
	defer puls.Stop()
	for {
		zeile := ": da\n\n"
		select {
		case <-r.Context().Done():
			return
		case <-a.ab.ctx.Done():
			return
		case <-c:
			zeile = "data: neu\n\n"
		case <-puls.C:
		}
		if _, err := io.WriteString(w, zeile); err != nil {
			return
		}
		if f.Flush() != nil {
			return
		}
		if zeile[0] == 'd' { // beim ersten Holen nicht bei jeder Mail melden
			select {
			case <-r.Context().Done():
				return
			case <-time.After(400 * time.Millisecond):
			}
		}
	}
}

func (a *App) apiSenden(w http.ResponseWriter, r *http.Request, b string) {
	r.Body = http.MaxBytesReader(w, r.Body, 40<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		fehler(w, errors.New("Die Mail ist zu groß (höchstens 40 MB) oder unvollständig"))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	var brief Brief
	if json.Unmarshal([]byte(r.FormValue("brief")), &brief) != nil {
		fehler(w, errors.New("Die Mail ist unvollständig"))
		return
	}
	for _, k := range r.MultipartForm.File["datei"] {
		f, err := k.Open()
		if err != nil {
			fehler(w, err)
			return
		}
		inhalt, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			fehler(w, err)
			return
		}
		brief.Dateien = append(brief.Dateien, Beilage{k.Filename, k.Header.Get("Content-Type"), inhalt})
	}
	err := a.sende(r.Context(), b, brief)
	if err == nil {
		if id := zahl32(r.FormValue("entwurf")); id > 0 {
			if e := a.sp.loescheEntwurf(b, id); e != nil {
				log.Printf("Entwurf entfernen: %v", e)
			}
		}
		a.ver.melde(b)
	}
	gib(w, obj{"ok": true}, err)
}

// ---------- Entwürfe ----------

func (s *Speicher) speichereEntwurf(besitzer string, id uint32, b Brief) (uint32, error) {
	inhalt, err := json.Marshal(b)
	if err != nil {
		return 0, err
	}
	jetzt := time.Now().Unix()
	if id != 0 {
		erg, err := s.db.Exec("UPDATE entwuerfe SET inhalt=?, geaendert=? WHERE id=? AND besitzer=?", inhalt, jetzt, id, besitzer)
		if err != nil {
			return 0, err
		}
		if n, _ := erg.RowsAffected(); n == 0 {
			return 0, errFehlt
		}
		return id, nil
	}
	err = s.db.QueryRow("INSERT INTO entwuerfe (besitzer, geaendert, inhalt) VALUES (?,?,?) RETURNING id", besitzer, jetzt, inhalt).Scan(&id)
	return id, err
}

func (s *Speicher) loescheEntwurf(besitzer string, id uint32) error {
	_, err := s.db.Exec("DELETE FROM entwuerfe WHERE id=? AND besitzer=?", id, besitzer)
	return err
}

func (a *App) apiEntwuerfe(w http.ResponseWriter, _ *http.Request, b string) {
	z, err := a.sp.db.Query("SELECT id, geaendert, inhalt FROM entwuerfe WHERE besitzer=? ORDER BY geaendert DESC", b)
	if err != nil {
		fehler(w, err)
		return
	}
	defer z.Close()
	aus := []obj{}
	for z.Next() {
		var id, zeit int64
		var inhalt string
		if err := z.Scan(&id, &zeit, &inhalt); err != nil {
			fehler(w, err)
			return
		}
		aus = append(aus, obj{"id": id, "geaendert": zeit, "brief": json.RawMessage(inhalt)})
	}
	gib(w, aus, z.Err())
}

func (a *App) apiEntwurf(w http.ResponseWriter, r *http.Request, b string) {
	var brief Brief
	if rein(w, r, &brief) {
		id, err := a.sp.speichereEntwurf(b, nummer(r, "id"), brief)
		gib(w, obj{"id": id}, err)
	}
}

func (a *App) apiEntwurfWeg(w http.ResponseWriter, r *http.Request, b string) {
	err := a.sp.loescheEntwurf(b, nummer(r, "id"))
	a.ver.melde(b)
	gib(w, obj{"ok": true}, err)
}

// ---------- Konten ----------

func (a *App) apiKonten(w http.ResponseWriter, _ *http.Request, b string) {
	konten, err := a.sp.konten("besitzer=?", b)
	aus := []obj{}
	for _, k := range konten {
		k.Kennwort = ""
		aus = append(aus, obj{"konto": k, "stand": a.ab.Zustand(k.ID)})
	}
	gib(w, aus, err)
}

func (a *App) apiVorschlag(w http.ResponseWriter, r *http.Request, _ string) {
	k, hinweis := vorschlag(r.Context(), r.URL.Query().Get("adresse"))
	gib(w, obj{"konto": k, "hinweis": hinweis}, nil)
}

// zielErlaubt lässt nur Ports für Mail zu. Welche Adressen gesperrt sind,
// prüft waehler beim Verbinden. Mailserver im eigenen LAN bleiben möglich.
func (a *App) zielErlaubt(k Konto) error {
	if !nurEntfernte.Load() {
		return nil
	}
	if !slices.Contains([]int{143, 993}, k.IMAPPort) || !slices.Contains([]int{25, 465, 587, 2525}, k.SMTPPort) {
		return errors.New("Erlaubt sind die Ports 143 und 993 für IMAP, 25, 465, 587 und 2525 für SMTP")
	}
	return nil
}

// apiKontoSpeichern speichert nur, was sich bei beiden Servern anmelden kann.
func (a *App) apiKontoSpeichern(w http.ResponseWriter, r *http.Request, b string) {
	var k Konto
	if !rein(w, r, &k) {
		return
	}
	k.Besitzer = b
	if err := k.pruefe(); err != nil {
		fehler(w, err)
		return
	}
	if k.ID != 0 {
		alt, err := a.sp.konto(b, k.ID)
		if err != nil {
			fehler(w, err)
			return
		}
		if k.Kennwort == "" {
			// Das gespeicherte Passwort geht nur an die Server, für die es eingegeben wurde.
			if k.IMAPHost != alt.IMAPHost || k.SMTPHost != alt.SMTPHost || k.IMAPPort != alt.IMAPPort || k.SMTPPort != alt.SMTPPort ||
				k.IMAPTLS != alt.IMAPTLS || k.SMTPTLS != alt.SMTPTLS || k.Nutzer != alt.Nutzer {
				fehler(w, errors.New("Für einen anderen Server oder Benutzernamen das Passwort bitte neu eingeben"))
				return
			}
			k.Kennwort = alt.Kennwort
		}
	}
	if k.Kennwort == "" {
		fehler(w, errors.New("Das Passwort fehlt"))
		return
	}
	if err := a.zielErlaubt(k); err != nil {
		fehler(w, err)
		return
	}
	c, err := verbinde(r.Context(), k, nil)
	if err != nil {
		fehler(w, err)
		return
	}
	c.Close()
	s, err := smtpVerbinde(r.Context(), k)
	if err != nil {
		fehler(w, err)
		return
	}
	s.Close()
	if err := a.sp.speichereKonto(&k); err != nil {
		fehler(w, err)
		return
	}
	a.ab.Starte(k)
	gib(w, obj{"id": k.ID}, nil)
}

func (a *App) apiKontoWeg(w http.ResponseWriter, r *http.Request, b string) {
	k, err := a.sp.konto(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	a.ab.Stoppe(k.ID)
	err = a.sp.loescheKonto(k.ID)
	a.ver.melde(b)
	gib(w, obj{"ok": true}, err)
}

// ---------- Regeln ----------

func (a *App) apiRegeln(w http.ResponseWriter, _ *http.Request, b string) {
	r, err := a.regeln(b)
	gib(w, r, err)
}

func (a *App) apiRegelSpeichern(w http.ResponseWriter, r *http.Request, b string) {
	var regel Regel
	if rein(w, r, &regel) {
		err := a.speichereRegel(b, &regel)
		gib(w, regel, err)
	}
}

func (a *App) apiRegelAnwenden(w http.ResponseWriter, r *http.Request, b string) {
	regeln, err := a.regeln(b)
	if err != nil {
		fehler(w, err)
		return
	}
	for _, regel := range regeln {
		if regel.ID == nummer(r, "id") {
			ids, err := a.eingangMit(b, regel.Suche)
			n := 0
			if err == nil {
				n, err = a.wendeAn(b, regel, ids)
			}
			gib(w, obj{"anzahl": n}, err)
			return
		}
	}
	fehler(w, errFehlt)
}

func (a *App) apiRegelWeg(w http.ResponseWriter, r *http.Request, b string) {
	_, err := a.sp.db.Exec("DELETE FROM regeln WHERE id=? AND besitzer=?", nummer(r, "id"), b)
	gib(w, obj{"ok": true}, err)
}

// ---------- KI ----------

func (a *App) apiZugaenge(w http.ResponseWriter, _ *http.Request, b string) {
	z, err := a.sp.db.Query("SELECT id, name, sortieren, angelegt, benutzt FROM zugaenge WHERE besitzer=? ORDER BY id", b)
	if err != nil {
		fehler(w, err)
		return
	}
	defer z.Close()
	aus := []Zugang{}
	for z.Next() {
		var x Zugang
		if err := z.Scan(&x.ID, &x.Name, &x.Sortieren, &x.Angelegt, &x.Benutzt); err != nil {
			fehler(w, err)
			return
		}
		aus = append(aus, x)
	}
	gib(w, aus, z.Err())
}

func (a *App) apiZugangNeu(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		Name      string `json:"name"`
		Sortieren bool   `json:"sortieren"`
	}
	if !rein(w, r, &p) {
		return
	}
	if p.Name = strings.TrimSpace(p.Name); p.Name == "" {
		p.Name = "KI-Zugang"
	}
	s, err := a.sp.neuerZugang(b, kuerze(p.Name, 80), p.Sortieren)
	gib(w, obj{"schluessel": s}, err)
}

func (a *App) apiZugangWeg(w http.ResponseWriter, r *http.Request, b string) {
	_, err := a.sp.db.Exec("DELETE FROM zugaenge WHERE id=? AND besitzer=?", nummer(r, "id"), b)
	gib(w, obj{"ok": true}, err)
}

func (a *App) apiKIFrage(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		Frage string `json:"frage"`
	}
	if rein(w, r, &p) {
		s, err := a.alsSuche(r.Context(), b, p.Frage)
		gib(w, obj{"suche": s}, err)
	}
}

func (a *App) apiKISortieren(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		IDs []uint32 `json:"ids"`
	}
	if rein(w, r, &p) {
		v, err := a.schlageVor(r.Context(), b, p.IDs)
		gib(w, v, err)
	}
}
