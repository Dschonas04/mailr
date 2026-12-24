package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"mailr/suche"

	"github.com/Dschonas04/baukasten/sso"
)

// App verbindet Speicher, Abgleich, Anmeldung und KI.
type App struct {
	sp  *Speicher
	ab  *Abgleich
	ver *Verteiler
	ki  *KI
	sso *sso.SSO
	v   Vorlagen
	// lokal: läuft im Programm auf dem Schreibtisch, ohne Anmeldung.
	lokal bool
	// gueltig ersetzt in Tests die Prüfung in besitzerGilt.
	gueltig func(besitzer string) bool
}

// kontoWeg läuft, wenn eine Person ihr Konto in Mailr verliert: ihre KI-Zugänge
// enden sofort, Postfächer, Regeln, Entwürfe und Termine werden hier gelöscht.
func (a *App) kontoWeg(_ context.Context, besitzer string) error {
	if _, err := a.sp.db.Exec("DELETE FROM zugaenge WHERE besitzer=?", besitzer); err != nil {
		return err
	}
	konten, err := a.sp.konten("besitzer=?", besitzer)
	if err != nil {
		return err
	}
	for _, k := range konten {
		a.ab.Stoppe(k.ID)
		if err := a.sp.loescheKonto(k.ID); err != nil {
			return err
		}
	}
	for _, t := range []string{"regeln", "entwuerfe", "termine", "kalenderabo", "pgp"} {
		if _, err := a.sp.db.Exec("DELETE FROM "+t+" WHERE besitzer=?", besitzer); err != nil {
			return err
		}
	}
	return nil
}

// besitzerGilt prüft, ob es die Person hinter einem KI-Zugang noch gibt. Beim
// Anbieter lässt sich ohne Anmeldung nur fragen, ob es noch derselbe ist;
// deshalb verfallen solche Zugänge, wenn sich die Person lange nicht anmeldet.
func (a *App) besitzerGilt(besitzer string) bool {
	if a.gueltig != nil {
		return a.gueltig(besitzer)
	}
	if a.lokal || a.sso.Notaus() {
		return besitzer == "lokal"
	}
	if name, ok := strings.CutPrefix(besitzer, "konto:"); ok {
		_, da := a.sso.Konto(name)
		return da
	}
	if !a.sso.An() || !strings.HasPrefix(besitzer, "oidc:"+a.sso.Konfig().Aussteller+"|") {
		return false
	}
	var zuletzt int64
	var stand string
	_ = a.sp.db.QueryRow("SELECT zeit, stand FROM besuche WHERE besitzer=?", besitzer).Scan(&zuletzt, &stand)
	return stand == a.ssoStand() && time.Since(time.Unix(zuletzt, 0)) < besuchFrist
}

// Mails kommen weiter an, nur der KI-Zugang ruht bis zur nächsten Anmeldung.
const besuchFrist = 30 * 24 * time.Hour

// besuch merkt sich, dass die Person angemeldet war, höchstens stündlich.
func (a *App) besuch(besitzer string) {
	_, _ = a.sp.db.Exec("INSERT INTO besuche VALUES (?,?,?) ON CONFLICT (besitzer) DO UPDATE SET zeit=excluded.zeit, stand=excluded.stand WHERE excluded.zeit-zeit>3600 OR excluded.stand<>stand",
		besitzer, time.Now().Unix(), a.ssoStand())
}

// ssoStand ändert sich mit Anbieter, Client und Freigabeliste. KI-Zugänge ruhen
// dann, bis sich die Person unter den neuen Regeln wieder angemeldet hat.
func (a *App) ssoStand() string {
	k := a.sso.Konfig()
	return hashe(k.Aussteller + "\x00" + k.ClientID + "\x00" + k.Erlaubt)
}

// Treffer ist eine Zeile der Liste.
type Treffer struct {
	Mail
	Absender   string         `json:"absender"`
	Ausschnitt []suche.Stueck `json:"ausschnitt"`
	Titel      []suche.Stueck `json:"titel"`
}

type Fund struct {
	Gesamt   int       `json:"gesamt"`
	Mails    []Treffer `json:"mails"`
	Hinweise []string  `json:"hinweise"`
	Mikros   int64     `json:"mikros"`
}

type Suchwunsch struct {
	Zeile      string
	Ordner     uint32
	Ab, Anzahl int
	Relevanz   bool
}

// passtOrdner: „rechnungen“ trifft den Ordner Einkauf/Rechnungen, „spam“ die Rolle.
func passtOrdner(o Ordner, name string) bool {
	name = suche.Falten(strings.TrimSpace(name))
	voll := suche.Falten(o.Name)
	if name == voll || name == o.Rolle {
		return true
	}
	if o.Trenner != "" {
		return strings.HasSuffix(voll, suche.Falten(o.Trenner)+name) || strings.HasPrefix(voll, name+suche.Falten(o.Trenner))
	}
	return false
}

// anfrage übersetzt die Suchzeile und beschränkt sie auf die Postfächer des
// Besitzers. Ohne diese Grenze sähe man fremde Mails, deshalb gibt es nur
// diesen einen Weg zur Suche.
func (a *App) anfrage(besitzer, zeile string, ordner uint32) (suche.Anfrage, error) {
	q := suche.Lies(zeile, time.Now())
	konten, err := a.sp.konten("besitzer=?", besitzer)
	if err != nil {
		return q, err
	}
	alle, err := a.sp.ordner("k.besitzer=?", besitzer)
	if err != nil {
		return q, err
	}
	q.Konten = map[uint32]bool{}
	for _, k := range konten {
		ok := len(q.KontoNamen) == 0
		for _, n := range q.KontoNamen {
			n = suche.Falten(n)
			ok = ok || strings.Contains(suche.Falten(k.Name), n) || strings.Contains(suche.Falten(k.Adresse), n)
		}
		if ok {
			q.Konten[k.ID] = true
		}
	}
	if len(q.OrdnerNamen) > 0 {
		q.Ordner = map[uint32]bool{}
		for _, n := range q.OrdnerNamen {
			gefunden := false
			for _, o := range alle {
				if passtOrdner(o, n) {
					q.Ordner[o.ID], gefunden = true, true
				}
			}
			if !gefunden {
				q.Fehler = append(q.Fehler, "Ordner „"+n+"“ gibt es nicht")
			}
		}
	} else if ordner != 0 {
		q.Ordner = map[uint32]bool{ordner: true}
		q.Doppelte = true
	}
	q.OhneOrdner = map[uint32]bool{}
	for _, o := range alle {
		// Spam und Papierkorb nur, wenn danach gefragt wird
		if q.Ordner == nil && (o.Rolle == Spam || o.Rolle == Papierkorb) {
			q.OhneOrdner[o.ID] = true
		}
		for _, n := range q.OhneOrdnerNamen {
			if passtOrdner(o, n) {
				q.OhneOrdner[o.ID] = true
			}
		}
	}
	return q, nil
}

func (a *App) suche(besitzer string, w Suchwunsch) (Fund, error) {
	q, err := a.anfrage(besitzer, w.Zeile, w.Ordner)
	if err != nil {
		return Fund{}, err
	}
	q.Ab, q.Anzahl = max(0, min(w.Ab, 1<<24)), max(1, min(w.Anzahl, 200))
	q.NachRelevanz = q.NachRelevanz || w.Relevanz
	e := a.sp.index.Suche(q)
	f := Fund{Gesamt: e.Gesamt, Mikros: e.Dauer.Microseconds(), Hinweise: append(q.Fehler, e.Hinweise...), Mails: []Treffer{}}
	mails, err := a.sp.mails(besitzer, e.IDs)
	if err != nil {
		return f, err
	}
	passt := e.Passt()
	for _, m := range mails {
		t := Treffer{Mail: m, Absender: anzeigename(m.Von), Titel: []suche.Stueck{{Text: m.Betreff}}}
		text := m.text
		if len(text) > 200000 {
			text = strings.ToValidUTF8(text[:200000], "")
		}
		t.Ausschnitt = suche.Ausschnitt(strings.Join(strings.Fields(text), " "), passt, 180)
		if passt != nil && m.Betreff != "" {
			t.Titel = suche.Ausschnitt(m.Betreff, passt, 2000)
		}
		f.Mails = append(f.Mails, t)
	}
	return f, nil
}

// ordnerMitRolle sucht im Konto den Ordner mit dieser Aufgabe.
func (a *App) ordnerMitRolle(konto uint32, rolle string) (Ordner, error) {
	o, err := a.sp.ordner("o.konto=? AND o.rolle=?", konto, rolle)
	if err != nil {
		return Ordner{}, err
	}
	if len(o) == 0 {
		return Ordner{}, fmt.Errorf("Das Konto hat keinen Ordner für „%s“", rolle)
	}
	return o[0], nil
}

// nachRolle verschiebt jede Mail in den passenden Ordner ihres Kontos.
func (a *App) nachRolle(besitzer string, ids []uint32, rolle string) error {
	mails, err := a.sp.mails(besitzer, ids)
	if err != nil {
		return err
	}
	nach := map[uint32][]uint32{}
	for _, m := range mails {
		nach[m.Konto] = append(nach[m.Konto], m.ID)
	}
	for konto, ids := range nach {
		ziel, err := a.ordnerMitRolle(konto, rolle)
		if err != nil && rolle == Archiv { // Gmail: archivieren heißt nur noch in „Alle Nachrichten“
			ziel, err = a.ordnerMitRolle(konto, Alle)
		}
		if err != nil {
			return err
		}
		if err := a.ab.Verschiebe(besitzer, ids, ziel); err != nil {
			return err
		}
	}
	return nil
}

// ---------- Regeln ----------

// Regel sortiert Mails, auf die eine Suche passt.
type Regel struct {
	ID      uint32  `json:"id"`
	Name    string  `json:"name"`
	Suche   string  `json:"suche"`
	Ordner  *uint32 `json:"ordner"`
	Gelesen bool    `json:"gelesen"`
	Stern   bool    `json:"stern"`
}

func (a *App) regeln(besitzer string) ([]Regel, error) {
	z, err := a.sp.db.Query("SELECT id, name, suche, ordner, gelesen, stern FROM regeln WHERE besitzer=? ORDER BY id", besitzer)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	aus := []Regel{}
	for z.Next() {
		var r Regel
		if err := z.Scan(&r.ID, &r.Name, &r.Suche, &r.Ordner, &r.Gelesen, &r.Stern); err != nil {
			return nil, err
		}
		aus = append(aus, r)
	}
	return aus, z.Err()
}

func (a *App) speichereRegel(besitzer string, r *Regel) error {
	r.Name, r.Suche = strings.TrimSpace(r.Name), strings.TrimSpace(r.Suche)
	if r.Suche == "" {
		return errors.New("Die Regel braucht eine Suche")
	}
	if q := suche.Lies(r.Suche, time.Now()); len(q.Fehler) > 0 {
		return errors.New(q.Fehler[0])
	}
	if r.Name == "" {
		r.Name = r.Suche
	}
	if r.Ordner == nil && !r.Gelesen && !r.Stern {
		return errors.New("Die Regel tut nichts: Ordner, gelesen oder Stern wählen")
	}
	if r.Ordner != nil {
		if _, err := a.sp.einOrdner(besitzer, *r.Ordner); err != nil {
			return errors.New("Den Ordner gibt es nicht")
		}
	}
	if r.ID == 0 {
		return a.sp.db.QueryRow("INSERT INTO regeln (besitzer, name, suche, ordner, gelesen, stern) VALUES (?,?,?,?,?,?) RETURNING id",
			besitzer, r.Name, r.Suche, r.Ordner, r.Gelesen, r.Stern).Scan(&r.ID)
	}
	_, err := a.sp.db.Exec("UPDATE regeln SET name=?, suche=?, ordner=?, gelesen=?, stern=? WHERE id=? AND besitzer=?",
		r.Name, r.Suche, r.Ordner, r.Gelesen, r.Stern, r.ID, besitzer)
	return err
}

// wendeAn führt aus, was die Regel verlangt. Mails aus anderen Konten als dem
// des Zielordners bleiben unberührt.
func (a *App) wendeAn(besitzer string, r Regel, ids []uint32) (int, error) {
	var ziel Ordner
	if r.Ordner != nil {
		var err error
		if ziel, err = a.sp.einOrdner(besitzer, *r.Ordner); err != nil {
			return 0, err
		}
		mails, err := a.sp.mails(besitzer, ids)
		if err != nil {
			return 0, err
		}
		ids = nil
		for _, m := range mails {
			if m.Konto == ziel.Konto && m.Ordner != ziel.ID {
				ids = append(ids, m.ID)
			}
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if r.Gelesen {
		if err := a.ab.Markiere(besitzer, ids, suche.Gelesen, true); err != nil {
			return 0, err
		}
	}
	if r.Stern {
		if err := a.ab.Markiere(besitzer, ids, suche.Markiert, true); err != nil {
			return 0, err
		}
	}
	if r.Ordner != nil {
		if err := a.ab.Verschiebe(besitzer, ids, ziel); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// neueMails wendet die Regeln auf den Eingang an. Die erste passende Regel mit
// Ordner beendet die Reihe, wie in Thunderbird.
func (a *App) neueMails(besitzer string, ids []uint32) {
	regeln, err := a.regeln(besitzer)
	if err != nil {
		log.Printf("Regeln: %v", err)
		return
	}
	for _, id := range ids {
		for _, r := range regeln {
			q, err := a.anfrage(besitzer, r.Suche, 0)
			if err != nil || len(q.Fehler) > 0 {
				continue
			}
			q.Nur, q.Anzahl, q.Doppelte = id, 1, true
			if a.sp.index.Suche(q).Gesamt == 0 {
				continue
			}
			if _, err := a.wendeAn(besitzer, r, []uint32{id}); err != nil {
				log.Printf("Regel %d: %v", r.ID, err)
			}
			if r.Ordner != nil {
				break
			}
		}
	}
}

// eingangMit liefert Mails aus den Eingängen, auf die eine Suche passt.
func (a *App) eingangMit(besitzer, zeile string) ([]uint32, error) {
	q, err := a.anfrage(besitzer, zeile, 0)
	if err != nil {
		return nil, err
	}
	if len(q.Fehler) > 0 {
		return nil, errors.New(q.Fehler[0])
	}
	if q.Ordner == nil {
		eingaenge, err := a.sp.ordner("k.besitzer=? AND o.rolle=?", besitzer, Eingang)
		if err != nil {
			return nil, err
		}
		q.Ordner = map[uint32]bool{}
		for _, o := range eingaenge {
			q.Ordner[o.ID] = true
		}
	}
	q.Anzahl, q.Doppelte = 5000, true
	return a.sp.index.Suche(q).IDs, nil
}

// ---------- Senden ----------

func (a *App) sende(ctx context.Context, besitzer string, b Brief) error {
	k, err := a.sp.konto(besitzer, b.Konto)
	if err != nil {
		return errors.New("Das Absenderkonto gibt es nicht")
	}
	if k, err = k.als(b.Von); err != nil {
		return err
	}
	var bezug *Nachricht
	if b.Antwort != 0 {
		m, err := a.sp.mail(besitzer, b.Antwort)
		if err != nil {
			return errors.New("Die beantwortete Mail gibt es nicht mehr")
		}
		roh, err := a.sp.hole(m.hash)
		if err != nil {
			return err
		}
		n := liesNachricht(roh)
		bezug = &n
	}
	if b.Weiter != 0 && len(b.WeiterAnhaenge) > 0 {
		_, roh, _, err := a.lade(besitzer, b.Weiter)
		if err != nil {
			return errors.New("Die weitergeleitete Mail gibt es nicht mehr")
		}
		for _, nr := range b.WeiterAnhaenge {
			if an, inhalt, ok := holeAnhang(roh, nr); ok {
				b.Dateien = append(b.Dateien, Beilage{an.Name, an.Typ, inhalt})
			}
		}
	}
	roh, an, err := b.baue(k, bezug)
	if err != nil {
		return err
	}
	if b.Verschluesselt || b.Unterschrieben {
		if b.Verschluesselt && strings.TrimSpace(b.Bcc) != "" {
			return errors.New("Bcc geht mit Verschlüsselung nicht: an den Schlüsseln wäre zu sehen, wer mitliest")
		}
		l, err := a.sp.schluessel(besitzer)
		if err != nil {
			return err
		}
		if roh, err = schuetze(roh, l, k.Adresse, an, b.Verschluesselt); err != nil {
			return err
		}
	}
	if err := versende(ctx, k, roh, an); err != nil {
		return err
	}
	// Ab hier ist die Mail draußen: Fehler danach nicht als gescheitertes Senden melden.
	if !legtSelbstAb(k) {
		if o, err := a.ordnerMitRolle(k.ID, Gesendet); err != nil {
			log.Printf("Kopie der gesendeten Mail: %v", err)
		} else if err := a.ab.LegeAb(o, roh); err != nil {
			log.Printf("Kopie der gesendeten Mail: %v", err)
		}
	}
	if b.Antwort != 0 {
		if err := a.ab.Markiere(besitzer, []uint32{b.Antwort}, suche.Beantwortet, true); err != nil {
			log.Printf("Als beantwortet markieren: %v", err)
		}
	}
	return nil
}
