package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ---------- Speicher ----------

type terminZeile struct {
	Termin
	weg bool
}

func (s *Speicher) termineRoh(besitzer, wo string, werte ...any) ([]terminZeile, error) {
	z, err := s.db.Query("SELECT id, konto, weg, inhalt FROM termine WHERE besitzer=? AND "+wo, append([]any{besitzer}, werte...)...)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	var aus []terminZeile
	for z.Next() {
		var t terminZeile
		var id, konto uint32
		var inhalt string
		if err := z.Scan(&id, &konto, &t.weg, &inhalt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(inhalt), &t.Termin); err != nil {
			return nil, err
		}
		t.ID, t.Konto = id, konto
		aus = append(aus, t)
	}
	return aus, z.Err()
}

func (s *Speicher) termin(besitzer string, id uint32) (Termin, error) {
	l, err := s.termineRoh(besitzer, "id=? AND weg=0", id)
	if err == nil && len(l) == 0 {
		err = errFehlt
	}
	if err != nil {
		return Termin{}, err
	}
	return l[0].Termin, nil
}

// speichereTermin ist der einzige Weg in die Tabelle. Hier gilt für alle: eine
// Reihe und ihre Ausnahmen sind zusammen geheim.
func (s *Speicher) speichereTermin(besitzer string, t *Termin, weg bool) error {
	if t.RID != 0 && !t.Geheim {
		err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM termine WHERE besitzer=? AND uid=? AND rid=0 AND inhalt->>'geheim'=1)", besitzer, t.UID).Scan(&t.Geheim)
		if err != nil {
			return err
		}
	}
	if t.RID == 0 && t.Geheim {
		if _, err := s.db.Exec("UPDATE termine SET inhalt=json_set(inhalt,'$.geheim',json('true')) WHERE besitzer=? AND uid=? AND rid<>0", besitzer, t.UID); err != nil {
			return err
		}
	}
	inhalt, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return s.db.QueryRow(`INSERT INTO termine (besitzer, uid, rid, konto, weg, inhalt) VALUES (?,?,?,?,?,?)
		ON CONFLICT (besitzer, uid, rid) DO UPDATE SET konto=excluded.konto, weg=excluded.weg, inhalt=excluded.inhalt RETURNING id`,
		besitzer, t.UID, t.RID, t.Konto, weg, string(inhalt)).Scan(&t.ID)
}

// termineVon liefert alle Vorkommen, die den Zeitraum berühren, nach Beginn.
func (s *Speicher) termineVon(besitzer string, von, bis time.Time) ([]Termin, error) {
	alle, err := s.termineRoh(besitzer, "1")
	if err != nil {
		return nil, err
	}
	type stelle struct {
		uid string
		rid int64
	}
	ersetzt := map[stelle]bool{}
	for _, t := range alle {
		if t.RID != 0 {
			ersetzt[stelle{t.UID, t.RID}] = true
		}
	}
	aus := []Termin{}
	for _, t := range alle {
		if t.weg {
			continue
		}
		a, b := von.Unix(), bis.Unix()
		if t.Ganztags {
			// Ganztägiges liegt auf UTC: der Tag des Betrachters zählt
			a = time.Date(von.Year(), von.Month(), von.Day(), 0, 0, 0, 0, time.UTC).Unix()
			e := bis.Add(-time.Second)
			b = time.Date(e.Year(), e.Month(), e.Day()+1, 0, 0, 0, 0, time.UTC).Unix()
		}
		laenge := t.Ende - t.Beginn
		beruehrt := func(x int64) bool { return x < b && (x+laenge > a || x >= a) }
		if t.Regel == "" {
			if beruehrt(t.Beginn) {
				aus = append(aus, t.Termin)
			}
			continue
		}
		n := 0
		for _, x := range vorkommen(t.Regel, time.Unix(t.Beginn, 0).In(t.ort()), time.Unix(a-laenge, 0), time.Unix(b, 0)) {
			u := x.Unix()
			if !beruehrt(u) || ersetzt[stelle{t.UID, u}] || slices.Contains(t.Ausser, u) {
				continue
			}
			if n++; n > maxVorkommen {
				break
			}
			v := t.Termin
			v.reiheAb = t.Beginn
			v.Beginn, v.Ende = u, u+laenge
			aus = append(aus, v)
		}
	}
	slices.SortStableFunc(aus, func(a, b Termin) int {
		if a.Beginn != b.Beginn {
			return int(max(-1, min(1, a.Beginn-b.Beginn)))
		}
		return strings.Compare(a.Titel, b.Titel)
	})
	return aus, nil
}

// ---------- Aus der Post ----------

func eigeneAdressen(konten []Konto) map[string]bool {
	aus := map[string]bool{}
	for _, k := range konten {
		if l, err := k.absender(); err == nil {
			for _, x := range l {
				aus[strings.ToLower(x.Address)] = true
			}
		}
	}
	return aus
}

func (a *App) vonMir(besitzer, von string) bool {
	k, err := a.sp.konten("besitzer=?", besitzer)
	return err == nil && eigeneAdressen(k)[adresse(von)]
}

// termineAus übernimmt die Termine einer neu abgelegten Mail. Spam, Papierkorb
// und Entwürfe bleiben draußen.
func (s *Speicher) termineAus(o Ordner, n Nachricht) {
	if len(n.Kalender) == 0 || o.Rolle == Spam || o.Rolle == Papierkorb || o.Rolle == Entwuerfe {
		return
	}
	if err := s.uebernimm(o.besitzer, o.Konto, n, false); err != nil {
		log.Printf("Termin aus Mail: %v", err)
	}
}

// uebernimm trägt die Termine einer Mail ein. Ändern und absagen darf nur, wer
// den Termin geschickt hat oder sein Organisator ist, und selbst angelegte
// Termine ändert keine Mail. von Hand: auch gelöschte wieder eintragen.
func (s *Speicher) uebernimm(besitzer string, konto uint32, n Nachricht, vonHand bool) error {
	konten, err := s.konten("besitzer=?", besitzer)
	if err != nil {
		return err
	}
	eigen, von := eigeneAdressen(konten), adresse(n.Von)
	alle := termineIn(n, maxJeMail)
	if vonHand { // nur, was die Mail auch anzeigt
		alle = termineIn(n, maxGezeigt)
	}
	for _, x := range alle {
		if vonHand && x.Methode == "CANCEL" {
			continue
		}
		t := x.Termin
		t.Quelle, t.Konto, t.Von, t.Mail = "mail", konto, von, n.Kennung
		t.Geheim = n.PGP != nil && n.PGP.Verschluesselt
		if err := s.uebernimmTermin(besitzer, x.Methode, t, eigen, vonHand); err != nil {
			return err
		}
	}
	return nil
}

// termineIn sind die ersten hoechstens Termine einer Mail, in fester Reihenfolge.
func termineIn(n Nachricht, hoechstens int) []MailTermin {
	aus := []MailTermin{}
	for _, roh := range n.Kalender {
		kal, err := liesICS(roh)
		if err != nil {
			continue
		}
		for _, t := range kal.Termine {
			if len(aus) == hoechstens {
				return aus
			}
			aus = append(aus, MailTermin{Termin: t, Methode: kal.Methode, Gleichzei: []string{}})
		}
	}
	return aus
}

func (s *Speicher) uebernimmTermin(besitzer, methode string, t Termin, eigen map[string]bool, vonHand bool) error {
	l, err := s.termineRoh(besitzer, "uid=? AND rid=?", t.UID, t.RID)
	if err != nil {
		return err
	}
	var alt *terminZeile
	if len(l) > 0 {
		alt = &l[0]
	}
	switch methode {
	case "REPLY":
		if alt == nil && t.RID != 0 { // Antwort nur auf einen Tag der Reihe
			if l, err = s.termineRoh(besitzer, "uid=? AND rid=0", t.UID); err != nil || len(l) == 0 {
				return err
			}
			alt = &l[0]
		}
		if alt == nil || alt.weg || alt.Quelle != "selbst" {
			return nil
		}
		for _, g := range t.Gaeste {
			for i := range alt.Gaeste {
				// Jeder antwortet nur für sich selbst
				if x := &alt.Gaeste[i]; x.Adresse == g.Adresse && g.Adresse == t.Von && g.Stand != "" && t.Folge >= alt.Folge {
					x.Stand = g.Stand
				}
			}
		}
		return s.speichereTermin(besitzer, &alt.Termin, false)
	case "", "REQUEST", "PUBLISH", "ADD", "CANCEL":
	default:
		return nil
	}
	if t.Von == "" && !vonHand {
		return nil // ohne Absender gäbe es niemanden, der ändern oder absagen darf
	}
	neu := t
	weg := false
	var weicht []uint32
	darf := func(x Termin) bool {
		return x.Quelle != "selbst" && t.Von != "" && (t.Von == x.Von || t.Von == x.Organisator.Adresse)
	}
	if t.RID != 0 {
		// Eine Ausnahme ändert die Reihe: dafür gilt dieselbe Frage wie für sie selbst.
		reihe, err := s.termineRoh(besitzer, "uid=? AND rid=0", t.UID)
		if err != nil {
			return err
		}
		if len(reihe) > 0 {
			if !darf(reihe[0].Termin) {
				return nil
			}
			weg = reihe[0].weg && !vonHand
		}
	} else if alt == nil {
		// Liegt zu derselben Kennung schon etwas von jemand anderem da, ist nicht zu
		// entscheiden, wer recht hat. Löschen darf eine Mail nichts: die Reihe kommt
		// dann nur von Hand in den Kalender.
		andere, err := s.termineRoh(besitzer, "uid=? AND rid<>0", t.UID)
		if err != nil {
			return err
		}
		for _, x := range andere {
			if x.Von == t.Von {
				continue
			}
			if !vonHand {
				return nil
			}
			if x.Quelle == "mail" { // von Hand gewählt ist diese Reihe, das Fremde weicht
				weicht = append(weicht, x.ID)
			}
		}
	}
	if alt != nil {
		if !darf(alt.Termin) {
			return nil
		}
		if t.Folge < alt.Folge || t.Folge == alt.Folge && t.Stempel < alt.Stempel {
			return nil
		}
		weg = weg || alt.weg && !vonHand && t.Folge == alt.Folge
		neu.Antwort, neu.Geheim = alt.Antwort, neu.Geheim || alt.Geheim
		if neu.Beginn != alt.Beginn || neu.Ende != alt.Ende || neu.Regel != alt.Regel {
			neu.Antwort = "" // zur neuen Zeit hat noch niemand zugesagt
		}
	}
	if methode == "CANCEL" {
		if alt != nil { // Absagen kommen oft ohne die Einzelheiten
			geheim := neu.Geheim
			neu = alt.Termin
			neu.Folge, neu.Stempel, neu.Geheim = t.Folge, t.Stempel, geheim
		} else if t.Beginn == 0 {
			return nil
		}
		neu.Abgesagt = true
	} else {
		neu.Einladung = methode == "REQUEST" && neu.Organisator.Adresse != "" && !eigen[neu.Organisator.Adresse]
	}
	// Gezählt wird, was danach neu als offene Reihe zu sehen wäre, egal ob es
	// vorher fehlte, gelöscht, beantwortet oder ein einzelner Termin war.
	offen := func(x Termin, weg bool) bool { return !weg && x.Regel != "" && x.Antwort == "" }
	// Wer eine Reihe verlegt, die schon im Kalender steht, kommt immer durch:
	// sonst könnte ein anderer Absender die Grenze füllen und das verhindern.
	steht := alt != nil && !alt.weg && alt.Regel != ""
	if offen(neu, weg) && !steht && !vonHand {
		var alle, seine int
		if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(COALESCE(inhalt->>'von','')=?),0) FROM termine WHERE besitzer=? AND weg=0 AND inhalt->>'quelle'='mail'
			AND COALESCE(inhalt->>'regel','')<>'' AND COALESCE(inhalt->>'antwort','')=''`, t.Von, besitzer).Scan(&alle, &seine); err != nil {
			return err
		}
		if alle >= maxReihen || seine >= maxReihenJe {
			log.Printf("Kalender: Reihe aus einer Mail nicht eingetragen, es sind schon %d unbeantwortet", alle)
			return nil
		}
	}
	if alt != nil && t.RID == 0 && t.Folge > alt.Folge {
		// Eine neue Fassung der Reihe ersetzt frühere Ausnahmen
		if _, err := s.db.Exec("DELETE FROM termine WHERE besitzer=? AND uid=? AND rid<>0 AND inhalt->>'quelle'='mail' AND inhalt->>'folge'<?", besitzer, t.UID, t.Folge); err != nil {
			return err
		}
	}
	for _, id := range weicht {
		if _, err := s.db.Exec("DELETE FROM termine WHERE id=? AND besitzer=?", id, besitzer); err != nil {
			return err
		}
	}
	return s.speichereTermin(besitzer, &neu, weg)
}

// termineNachtragen liest einmalig die Mails, die schon vor dem Kalender da waren.
func (s *Speicher) termineNachtragen(ctx context.Context) {
	var da bool
	if err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM meta WHERE name='kalender')").Scan(&da); err != nil || da {
		return
	}
	ids, err := s.ids("SELECT id FROM mails ORDER BY datum")
	if err != nil {
		log.Printf("Termine nachtragen: %v", err)
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return // beim nächsten Start noch einmal
		}
		var o Ordner
		var hash string
		err := s.db.QueryRow(`SELECT m.hash, o.id, o.konto, o.rolle, k.besitzer FROM mails m JOIN ordner o ON o.id=m.ordner JOIN konten k ON k.id=m.konto WHERE m.id=?`, id).
			Scan(&hash, &o.ID, &o.Konto, &o.Rolle, &o.besitzer)
		if err != nil {
			continue // inzwischen gelöscht
		}
		if roh, err := s.hole(hash); err == nil {
			s.termineAus(o, liesNachricht(roh))
		}
	}
	if _, err := s.db.Exec("INSERT OR IGNORE INTO meta VALUES ('kalender','1')"); err != nil {
		log.Printf("Termine nachtragen: %v", err)
	}
}

// MailTermin ist ein Termin, wie ihn die Leseansicht zeigt.
type MailTermin struct {
	Termin
	Methode string `json:"methode"`
	// Da: steht so im Kalender. Veraltet: dort steht schon eine neuere Fassung.
	Da        bool     `json:"da"`
	Veraltet  bool     `json:"veraltet"`
	Gleichzei []string `json:"gleichzeitig"`
}

func (a *App) termineDerMail(besitzer string, n Nachricht) ([]MailTermin, error) {
	aus := termineIn(n, maxGezeigt)
	for i := range aus {
		m := &aus[i]
		beginn, uid := m.Beginn, m.UID
		l, err := a.sp.termineRoh(besitzer, "uid=? AND rid=? AND weg=0", uid, m.RID)
		if err != nil {
			return nil, err
		}
		if len(l) > 0 {
			k := l[0]
			m.Veraltet = k.Folge > m.Folge || k.Abgesagt && m.Methode != "CANCEL"
			m.Da, m.ID, m.Antwort, m.Einladung, m.Quelle, m.Abgesagt = true, k.ID, k.Antwort, k.Einladung, k.Quelle, k.Abgesagt
			if m.Titel == "" {
				m.Titel = k.Titel
			}
			if beginn == 0 {
				m.Beginn, m.Ende, m.Ganztags = k.Beginn, k.Ende, k.Ganztags
			}
		}
		if m.Ganztags || m.Abgesagt || m.Methode == "REPLY" || m.Methode == "CANCEL" || m.Ende-m.Beginn >= 7*86400 {
			continue
		}
		andere, err := a.sp.termineVon(besitzer, time.Unix(m.Beginn, 0), time.Unix(max(m.Ende, m.Beginn+1), 0))
		if err != nil {
			return nil, err
		}
		for _, x := range andere {
			if x.UID != uid && !x.Ganztags && !x.Abgesagt && x.Antwort != "nein" && x.Ende > m.Beginn && len(m.Gleichzei) < 3 {
				m.Gleichzei = append(m.Gleichzei, x.Titel)
			}
		}
	}
	return aus, nil
}

// ---------- Antworten und einladen ----------

func wannText(t Termin) string {
	tage := []string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}
	if t.Ganztags {
		b, e := time.Unix(t.Beginn, 0).UTC(), time.Unix(t.Ende-1, 0).UTC()
		s := tage[b.Weekday()] + ", " + b.Format("02.01.2006")
		if b.YearDay() != e.YearDay() || b.Year() != e.Year() {
			s += " bis " + e.Format("02.01.2006")
		}
		return s
	}
	b := time.Unix(t.Beginn, 0).In(t.ort())
	return tage[b.Weekday()] + ", " + b.Format("02.01.2006, 15:04 Uhr") + b.Format(" (MST)")
}

// ich findet heraus, unter welcher Adresse der Termin die Person eingeladen hat.
func (a *App) eingeladenAls(besitzer string, t Termin) (Konto, Teilnehmer, error) {
	k, err := a.sp.konto(besitzer, t.Konto)
	if err != nil {
		return k, Teilnehmer{}, errors.New("Das Postfach zu dieser Einladung gibt es nicht mehr")
	}
	l, err := k.absender()
	if err != nil {
		return k, Teilnehmer{}, err
	}
	for _, x := range l {
		for _, g := range t.Gaeste {
			if strings.EqualFold(g.Adresse, x.Address) {
				k, err = k.als(x.Address)
				return k, Teilnehmer{Name: x.Name, Adresse: x.Address}, err
			}
		}
	}
	return k, Teilnehmer{Name: k.Absender, Adresse: k.Adresse}, nil
}

func (a *App) apiTerminAntwort(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		Antwort string `json:"antwort"`
	}
	if !rein(w, r, &p) {
		return
	}
	wort := map[string]string{"ja": "Zusage", "vielleicht": "Mit Vorbehalt", "nein": "Absage"}[p.Antwort]
	t, err := a.sp.termin(b, nummer(r, "id"))
	switch {
	case err != nil:
	case wort == "":
		err = errors.New("Antworten kann man mit ja, vielleicht oder nein")
	case !t.Einladung || t.Abgesagt:
		err = errors.New("Auf diesen Termin wartet niemand auf eine Antwort")
	}
	if err != nil {
		fehler(w, err)
		return
	}
	k, ich, err := a.eingeladenAls(b, t)
	if err != nil {
		fehler(w, err)
		return
	}
	ich.Stand = p.Antwort
	antwort := t
	antwort.Gaeste = []Teilnehmer{ich}
	text := wort + ": " + t.Titel + "\n" + wannText(t)
	an := mail.Address{Name: t.Organisator.Name, Address: t.Organisator.Adresse}
	err = a.sende(r.Context(), b, Brief{Konto: k.ID, Von: ich.Adresse, An: an.String(), Betreff: wort + ": " + t.Titel, Text: text,
		Kalender: schreibICS("REPLY", []Termin{antwort}), Methode: "REPLY", Verschluesselt: t.Geheim})
	if err != nil {
		fehler(w, err)
		return
	}
	t.Antwort = p.Antwort
	err = a.sp.speichereTermin(b, &t, false)
	a.ver.melde(b)
	gib(w, obj{"ok": true}, err)
}

// ladeEin verschickt eine Einladung oder Absage an die Gäste.
func (a *App) ladeEin(ctx context.Context, besitzer, methode string, t Termin, gaeste []Teilnehmer) error {
	if len(gaeste) == 0 {
		return nil
	}
	var an []string
	for _, g := range gaeste {
		an = append(an, (&mail.Address{Name: g.Name, Address: g.Adresse}).String())
	}
	wort := "Einladung"
	if methode == "CANCEL" {
		wort, t.Gaeste = "Abgesagt", gaeste
	} else if t.Folge > 0 {
		wort = "Geändert"
	}
	text := t.Titel + "\n" + wannText(t)
	if t.Ort != "" {
		text += "\n" + t.Ort
	}
	if t.Notiz != "" {
		text += "\n\n" + t.Notiz
	}
	return a.sende(ctx, besitzer, Brief{Konto: t.Konto, Von: t.Absender, An: strings.Join(an, ", "), Betreff: wort + ": " + t.Titel, Text: text,
		Kalender: schreibICS(methode, []Termin{t}), Methode: methode, Verschluesselt: t.Geheim})
}

func (a *App) apiTerminSpeichern(w http.ResponseWriter, r *http.Request, b string) {
	var p struct {
		ID       uint32 `json:"id"`
		Titel    string `json:"titel"`
		Ort      string `json:"ort"`
		Notiz    string `json:"notiz"`
		Beginn   string `json:"beginn"` // 2026-12-24T14:00 oder 2026-12-24
		Ende     string `json:"ende"`   // ganztägig: der letzte Tag
		Ganztags bool   `json:"ganztags"`
		Zone     string `json:"zone"`
		Regel    string `json:"regel"`
		Gaeste   string `json:"gaeste"`
		Konto    uint32 `json:"konto"`
		Von      string `json:"von"`
		Mail     string `json:"mail"`
		Geheim   bool   `json:"geheim"`
	}
	if !rein(w, r, &p) {
		return
	}
	t := Termin{Quelle: "selbst", Stempel: time.Now().Unix()}
	var alt []Teilnehmer
	if p.ID != 0 {
		da, err := a.sp.termin(b, p.ID)
		if err == nil && da.Quelle != "selbst" && (da.Einladung || da.Quelle == "mail") {
			err = errors.New("Diesen Termin kann nur ändern, wer ihn geschickt hat")
		}
		if err != nil {
			fehler(w, err)
			return
		}
		t, alt = da, da.Gaeste
		t.Folge++
		t.Quelle, t.Stempel = "selbst", time.Now().Unix()
	} else {
		zufall := make([]byte, 16)
		_, _ = rand.Read(zufall)
		t.Geheim = p.Geheim
		t.UID, t.Mail = hex.EncodeToString(zufall)+"@mailr", kuerze(p.Mail, 500)
	}
	t.Titel, t.Ort, t.Notiz = kuerze(strings.Join(strings.Fields(p.Titel), " "), 500), kuerze(strings.TrimSpace(p.Ort), 1000), kuerze(strings.TrimSpace(p.Notiz), maxTerminTexte)
	if t.Titel == "" {
		fehler(w, errors.New("Der Termin braucht einen Titel"))
		return
	}
	t.Ganztags, t.Zone = p.Ganztags, p.Zone
	if _, ok := ladeZone(p.Zone); !ok {
		t.Zone = ""
	}
	form := "2006-01-02T15:04"
	if t.Ganztags {
		form, t.Zone = time.DateOnly, ""
	}
	beginn, err := time.ParseInLocation(form, p.Beginn, t.ort())
	ende, err2 := time.ParseInLocation(form, p.Ende, t.ort())
	if err != nil || err2 != nil || beginn.Before(fruehester) || ende.Year() > 9000 {
		fehler(w, errors.New("Beginn und Ende angeben"))
		return
	}
	if t.Ganztags {
		ende = ende.AddDate(0, 0, 1)
	}
	if ende.Before(beginn) {
		fehler(w, errors.New("Das Ende liegt vor dem Beginn"))
		return
	}
	if t.Beginn != beginn.Unix() || t.Regel != p.Regel {
		t.Ausser = nil
	}
	anders := t.Beginn != beginn.Unix() || t.Ende != ende.Unix()
	t.Beginn, t.Ende, t.Regel = beginn.Unix(), ende.Unix(), strings.ToUpper(strings.TrimSpace(p.Regel))
	if t.Regel != "" {
		if !trifft(t.Regel, beginn) {
			fehler(w, errors.New("Diese Wiederholung kann Mailr nicht"))
			return
		}
	}
	liste, err := leseAdressen(p.Gaeste)
	if err != nil || len(liste) > maxGaeste {
		if err == nil {
			err = fmt.Errorf("Höchstens %d Gäste", maxGaeste)
		}
		fehler(w, err)
		return
	}
	t.Gaeste, t.Organisator = nil, Teilnehmer{}
	if len(liste) > 0 {
		k, err := a.sp.konto(b, p.Konto)
		if err == nil {
			k, err = k.als(p.Von)
		}
		if err != nil {
			fehler(w, errors.New("Zum Einladen bitte ein Postfach wählen"))
			return
		}
		t.Konto, t.Absender, t.Organisator = k.ID, k.Adresse, Teilnehmer{Name: k.Absender, Adresse: strings.ToLower(k.Adresse)}
	}
	for _, x := range liste {
		g := Teilnehmer{Name: x.Name, Adresse: strings.ToLower(x.Address)}
		if slices.ContainsFunc(t.Gaeste, func(y Teilnehmer) bool { return y.Adresse == g.Adresse }) || g.Adresse == t.Organisator.Adresse {
			continue
		}
		for _, y := range alt {
			if y.Adresse == g.Adresse && !anders {
				g.Stand = y.Stand
			}
		}
		t.Gaeste = append(t.Gaeste, g)
	}
	if err := a.sp.speichereTermin(b, &t, false); err != nil {
		fehler(w, err)
		return
	}
	a.ver.melde(b)
	var ausgeladen []Teilnehmer
	for _, y := range alt {
		if !slices.ContainsFunc(t.Gaeste, func(x Teilnehmer) bool { return x.Adresse == y.Adresse }) {
			ausgeladen = append(ausgeladen, y)
		}
	}
	err = a.ladeEin(r.Context(), b, "REQUEST", t, t.Gaeste)
	if err == nil {
		err = a.ladeEin(r.Context(), b, "CANCEL", t, ausgeladen)
	}
	hinweis := ""
	if err != nil {
		hinweis = "Der Termin ist gespeichert, aber die Gäste haben keine Mail bekommen: " + err.Error()
	}
	gib(w, obj{"id": t.ID, "hinweis": hinweis}, nil)
}

// apiTerminWeg löscht einen Termin, mit ?nur=<Beginn> nur einen Tag der Reihe.
func (a *App) apiTerminWeg(w http.ResponseWriter, r *http.Request, b string) {
	t, err := a.sp.termin(b, nummer(r, "id"))
	if err != nil {
		fehler(w, err)
		return
	}
	hinweis := ""
	gaeste := t.Gaeste
	if t.Quelle != "selbst" {
		gaeste = nil
	}
	if nur, _ := strconv.ParseInt(r.URL.Query().Get("nur"), 10, 64); nur != 0 && t.Regel != "" {
		if len(t.Ausser) >= 1000 {
			fehler(w, errors.New("Zu viele Ausnahmen, bitte die Reihe neu anlegen"))
			return
		}
		t.Ausser = append(t.Ausser, nur)
		if t.Quelle == "selbst" {
			t.Folge++
		}
		if err = a.sp.speichereTermin(b, &t, false); err == nil {
			err = a.ladeEin(r.Context(), b, "REQUEST", t, gaeste)
		}
	} else {
		// Er bleibt als gelöscht vermerkt, sonst käme er mit der nächsten Kopie
		// der Mail zurück, auch mit der eigenen Absage unter Gesendet.
		if err = a.sp.speichereTermin(b, &t, true); err == nil && t.RID == 0 {
			_, err = a.sp.db.Exec("UPDATE termine SET weg=1 WHERE besitzer=? AND uid=? AND rid<>0", b, t.UID)
		}
		if err == nil {
			t.Folge++
			err = a.ladeEin(r.Context(), b, "CANCEL", t, gaeste)
		}
	}
	if err != nil && len(gaeste) > 0 {
		hinweis, err = "Gelöscht, aber die Gäste haben keine Mail bekommen: "+err.Error(), nil
	}
	a.ver.melde(b)
	gib(w, obj{"hinweis": hinweis}, err)
}

// ---------- Ansehen, einlesen, abonnieren ----------

func (a *App) apiTermine(w http.ResponseWriter, r *http.Request, b string) {
	zahl := func(n string) int64 { z, _ := strconv.ParseInt(r.URL.Query().Get(n), 10, 64); return z }
	von, bis := time.Unix(zahl("von"), 0), time.Unix(zahl("bis"), 0)
	if !bis.After(von) || bis.Sub(von) > 400*24*time.Hour || von.Year() < 1900 || bis.Year() > 9000 {
		fehler(w, errors.New("Zeitraum nicht verstanden"))
		return
	}
	// Die Zone des Browsers entscheidet, welcher Tag gemeint ist.
	if l, ok := ladeZone(r.URL.Query().Get("zone")); ok {
		von, bis = von.In(l), bis.In(l)
	}
	l, err := a.sp.termineVon(b, von, bis)
	if err != nil {
		fehler(w, err)
		return
	}
	// Die Mail zum Termin, falls es sie noch gibt
	nummern := map[string]uint32{}
	type zeile struct {
		Termin
		MailNr  uint32 `json:"mailNr,omitempty"`
		ReiheAb int64  `json:"reiheAb,omitempty"` // Beginn des ersten Tags
	}
	aus := []zeile{}
	for _, t := range l {
		nr, bekannt := nummern[t.Mail]
		if !bekannt && t.Mail != "" {
			err := a.sp.db.QueryRow("SELECT m.id FROM mails m JOIN konten k ON k.id=m.konto WHERE k.besitzer=? AND m.kennung=? LIMIT 1", b, t.Mail).Scan(&nr)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				fehler(w, err)
				return
			}
			nummern[t.Mail] = nr
		}
		aus = append(aus, zeile{t, nr, t.reiheAb})
	}
	frei := []Feiertag{}
	for j := von.Year(); j <= bis.Year(); j++ {
		for _, f := range feiertage(j) {
			if f.Tag >= von.Format(time.DateOnly) && f.Tag < bis.Format(time.DateOnly) {
				frei = append(frei, f)
			}
		}
	}
	gib(w, obj{"termine": aus, "feiertage": frei}, nil)
}

func (a *App) apiMailTermine(w http.ResponseWriter, r *http.Request, b string) {
	m, _, n, err := a.lade(b, nummer(r, "id"))
	if err == nil {
		err = a.sp.uebernimm(b, m.Konto, n, true)
	}
	a.ver.melde(b)
	gib(w, obj{"ok": true}, err)
}

func (a *App) apiTermineEinlesen(w http.ResponseWriter, r *http.Request, b string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxICS+4096)
	var roh []byte
	f, _, err := r.FormFile("datei")
	if err == nil {
		defer f.Close()
		roh, err = io.ReadAll(f)
	}
	if err != nil {
		fehler(w, errors.New("Die Kalenderdatei fehlt oder ist zu groß"))
		return
	}
	kal, err := liesICS(string(roh))
	if err != nil {
		fehler(w, err)
		return
	}
	n := 0
	for _, t := range kal.Termine {
		l, err := a.sp.termineRoh(b, "uid=? AND rid=?", t.UID, t.RID)
		if err != nil {
			fehler(w, err)
			return
		}
		// Was aus der Post kam oder hier entstand, bleibt, wie es ist.
		if len(l) > 0 && !l[0].weg && l[0].Quelle != "import" {
			continue
		}
		t.Quelle, t.Geheim = "import", t.Geheim || len(l) > 0 && l[0].Geheim
		if err := a.sp.speichereTermin(b, &t, false); err != nil {
			fehler(w, err)
			return
		}
		n++
	}
	a.ver.melde(b)
	gib(w, obj{"anzahl": n, "gesamt": len(kal.Termine)}, nil)
}

// alsDatei gibt den ganzen Kalender aus. fuerAbo verhüllt Geheimes: die Adresse
// eines Abos liegt bei anderen Programmen und Diensten.
func (a *App) alsDatei(w http.ResponseWriter, besitzer string, fuerAbo bool) {
	l, err := a.sp.termineRoh(besitzer, "weg=0")
	if err != nil {
		fehler(w, err)
		return
	}
	var aus []Termin
	for _, t := range l {
		if t.Antwort == "nein" {
			continue
		}
		if fuerAbo {
			t.Termin = t.verhuellt()
		}
		if t.Einladung && t.Antwort == "" {
			t.Titel += " (offen)"
		}
		// Ohne Gäste: der abonnierende Kalender soll niemandem schreiben.
		t.Gaeste, t.Organisator = nil, Teilnehmer{}
		aus = append(aus, t.Termin)
	}
	k := w.Header()
	k.Set("Content-Type", "text/calendar; charset=utf-8")
	k.Set("Content-Disposition", `attachment; filename="mailr.ics"`)
	k.Set("Cache-Control", "private, no-store")
	_, _ = io.WriteString(w, schreibICS("PUBLISH", aus))
}

func (a *App) apiTermineDatei(w http.ResponseWriter, _ *http.Request, b string) {
	a.alsDatei(w, b, false)
}

// abo liefert den Kalender an Telefone und andere Programme. Der Schlüssel
// steht in der Adresse, weil Kalender keine andere Anmeldung können.
func (a *App) abo(w http.ResponseWriter, r *http.Request) {
	schluessel, ok := strings.CutSuffix(r.PathValue("datei"), ".ics")
	var besitzer string
	if !ok || a.sp.db.QueryRow("SELECT besitzer FROM kalenderabo WHERE hash=?", hashe(schluessel)).Scan(&besitzer) != nil || !a.besitzerGilt(besitzer) {
		http.Error(w, "Diesen Kalender gibt es nicht", http.StatusNotFound)
		return
	}
	a.alsDatei(w, besitzer, true)
}

func (a *App) apiAbo(w http.ResponseWriter, _ *http.Request, b string) {
	var an bool
	err := a.sp.db.QueryRow("SELECT EXISTS (SELECT 1 FROM kalenderabo WHERE besitzer=?)", b).Scan(&an)
	gib(w, obj{"an": an}, err)
}

func (a *App) apiAboNeu(w http.ResponseWriter, _ *http.Request, b string) {
	z := make([]byte, 32)
	_, _ = rand.Read(z)
	schluessel := base64.RawURLEncoding.EncodeToString(z)
	_, err := a.sp.db.Exec("INSERT INTO kalenderabo VALUES (?,?) ON CONFLICT (besitzer) DO UPDATE SET hash=excluded.hash", b, hashe(schluessel))
	gib(w, obj{"weg": "/abo/" + schluessel + ".ics"}, err)
}

func (a *App) apiAboWeg(w http.ResponseWriter, _ *http.Request, b string) {
	_, err := a.sp.db.Exec("DELETE FROM kalenderabo WHERE besitzer=?", b)
	gib(w, obj{"ok": true}, err)
}
