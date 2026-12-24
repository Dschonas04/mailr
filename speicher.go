package main

import (
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mailr/suche"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// Speicher hält die Mails: Kopfdaten und Text in SQLite, die Originale
// gepackt als Dateien, dazu den Suchindex im Arbeitsspeicher.
type Speicher struct {
	db     *sql.DB
	index  *suche.Index
	pfad   string
	datei  string // Abzug des Index
	siegel cipher.AEAD

	// schreib hält die Reihenfolge ein: IDs müssen im Index wachsen.
	schreib   sync.Mutex
	geaendert bool
}

func oeffneSpeicher(pfad string) (*Speicher, error) {
	if err := os.MkdirAll(filepath.Join(pfad, "roh"), 0o700); err != nil {
		return nil, err
	}
	s := &Speicher{pfad: pfad}
	schluessel, err := ladeSchluessel(filepath.Join(pfad, "schluessel"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(schluessel)
	if err != nil {
		return nil, err
	}
	if s.siegel, err = cipher.NewGCM(block); err != nil {
		return nil, err
	}
	s.db, err = sql.Open("sqlite", "file:"+filepath.Join(pfad, "mailr.db")+
		"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(schemaSQL); err != nil {
		return nil, fmt.Errorf("Schema: %w", err)
	}
	if err := s.ergaenze("konten", "weitere", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return nil, fmt.Errorf("Schema: %w", err)
	}
	return s, s.ladeIndex()
}

// ergaenze fügt eine Spalte hinzu, die es in älteren Datenbanken noch nicht gibt.
func (s *Speicher) ergaenze(tabelle, spalte, art string) error {
	var da bool
	if err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM pragma_table_info(?) WHERE name=?)", tabelle, spalte).Scan(&da); err != nil || da {
		return err
	}
	_, err := s.db.Exec("ALTER TABLE " + tabelle + " ADD COLUMN " + spalte + " " + art)
	return err
}

// ladeSchluessel: aus MAILR_SCHLUESSEL (64 Hexzeichen) oder einer Datei neben
// der Datenbank, die beim ersten Start entsteht.
func ladeSchluessel(datei string) ([]byte, error) {
	roh := os.Getenv("MAILR_SCHLUESSEL")
	if roh == "" {
		b, err := os.ReadFile(datei)
		if errors.Is(err, os.ErrNotExist) {
			neu := make([]byte, 32)
			_, _ = rand.Read(neu)
			return neu, os.WriteFile(datei, []byte(hex.EncodeToString(neu)), 0o600)
		}
		if err != nil {
			return nil, err
		}
		roh = string(b)
	}
	k, err := hex.DecodeString(strings.TrimSpace(roh))
	if err != nil || len(k) != 32 {
		return nil, errors.New("der Schlüssel muss aus 64 Hexzeichen bestehen")
	}
	return k, nil
}

func (s *Speicher) versiegle(klar string) []byte {
	n := make([]byte, s.siegel.NonceSize())
	_, _ = rand.Read(n)
	return s.siegel.Seal(n, n, []byte(klar), nil)
}

func (s *Speicher) entsiegle(b []byte) (string, error) {
	if len(b) < s.siegel.NonceSize() {
		return "", errors.New("Passwort nicht lesbar")
	}
	k, err := s.siegel.Open(nil, b[:s.siegel.NonceSize()], b[s.siegel.NonceSize():], nil)
	if err != nil {
		return "", errors.New("Passwort nicht lesbar, wurde der Schlüssel getauscht?")
	}
	return string(k), nil
}

func (s *Speicher) ladeIndex() error {
	// Der Name der Datei hängt an der Datenbank: eine neue Datenbank vergibt
	// dieselben IDs für andere Mails.
	var kennung string
	if err := s.db.QueryRow("SELECT wert FROM meta WHERE name='kennung'").Scan(&kennung); err != nil {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		kennung = hex.EncodeToString(b)
		if _, err := s.db.Exec("INSERT INTO meta VALUES ('kennung', ?)", kennung); err != nil {
			return err
		}
	}
	s.datei = filepath.Join(s.pfad, "index-"+kennung)
	var hoechste uint32
	if err := s.db.QueryRow("SELECT COALESCE(MAX(seq),0) FROM sqlite_sequence WHERE name='mails'").Scan(&hoechste); err != nil {
		return err
	}
	beginn := time.Now()
	x, err := suche.Lade(s.datei)
	if err != nil || x.Letzte() > hoechste {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("Suchindex wird neu aufgebaut: %v", err)
		}
		x = suche.Neu()
	}
	s.index = x
	alle := map[uint32]suche.Attribut{}
	zeilen, err := s.db.Query("SELECT id, konto, ordner, datum, marken, groesse, gruppe FROM mails")
	if err != nil {
		return err
	}
	for zeilen.Next() {
		var id uint32
		var a suche.Attribut
		var g int64
		if err := zeilen.Scan(&id, &a.Konto, &a.Ordner, &a.Datum, &a.Marken, &a.Groesse, &g); err != nil {
			zeilen.Close()
			return err
		}
		a.Gruppe = uint64(g)
		alle[id] = a
	}
	if err := zeilen.Err(); err != nil {
		return err
	}
	bekannt := x.Letzte()
	x.NurDiese(alle)
	// Was seit dem letzten Abzug kam, aus der Datenbank nachtragen
	zeilen, err = s.db.Query(`SELECT m.id, m.betreff, m.von, m.an || ' ' || m.cc, m.dateien, COALESCE(t.text,'')
		FROM mails m LEFT JOIN texte t ON t.mail=m.id WHERE m.id>? ORDER BY m.id`, bekannt)
	if err != nil {
		return err
	}
	defer zeilen.Close()
	n := 0
	for zeilen.Next() {
		var d suche.Dok
		if err := zeilen.Scan(&d.ID, &d.Betreff, &d.Von, &d.An, &d.Datei, &d.Text); err != nil {
			return err
		}
		d.Attribut = alle[d.ID]
		x.Dazu(d)
		n++
	}
	s.geaendert = n > 0
	log.Printf("Suchindex bereit: %d Mails, davon %d nachgetragen, in %s", x.Stand().Mails, n, time.Since(beginn).Round(time.Millisecond))
	return zeilen.Err()
}

// sichereIndex schreibt den Abzug, wenn sich etwas geändert hat.
func (s *Speicher) sichereIndex() {
	s.schreib.Lock()
	neu := s.geaendert
	s.geaendert = false
	s.schreib.Unlock()
	if !neu {
		return
	}
	if err := s.index.Speichere(s.datei); err != nil {
		log.Printf("Suchindex sichern: %v", err)
	}
}

func (s *Speicher) laufend(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sichereIndex()
		}
	}
}

func (s *Speicher) Zu() error {
	s.sichereIndex()
	return s.db.Close()
}

// ---------- Originale ----------

func (s *Speicher) rohPfad(hash string) string {
	return filepath.Join(s.pfad, "roh", hash[:2], hash+".gz")
}

// legeAb speichert ein Original. Gleiche Mails (bei Gmail liegt jede auch in
// „Alle Nachrichten“) belegen den Platz nur einmal.
func (s *Speicher) legeAb(roh []byte) (string, error) {
	h := sha256.Sum256(roh)
	hash := hex.EncodeToString(h[:])
	p := s.rohPfad(hash)
	if _, err := os.Stat(p); err == nil {
		return hash, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(p), "neu-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	z, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if _, err = z.Write(roh); err == nil {
		err = z.Close()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	return hash, os.Rename(f.Name(), p)
}

func (s *Speicher) hole(hash string) ([]byte, error) {
	f, err := os.Open(s.rohPfad(hash))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(z)
}

// ---------- Mails ----------

func zahlAus(s string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return int64(h.Sum64())
}

// neueMail legt eine Mail ab und nimmt sie in den Index. Gibt es sie schon,
// ist id 0.
func (s *Speicher) neueMail(o Ordner, uid uint32, marken suche.Marke, eingang time.Time, roh []byte) (id uint32, err error) {
	n := liesNachricht(roh)
	datum := n.Datum
	// Ohne oder mit unsinnigem Datum zählt der Eingang beim Server.
	if datum.IsZero() || datum.Year() < 1980 || (!eingang.IsZero() && datum.After(eingang.Add(48*time.Hour))) {
		datum = eingang
	}
	var dateien []string
	for _, a := range n.Anhaenge {
		dateien = append(dateien, a.Name)
		if a.Kennung == "" || !strings.HasPrefix(a.Typ, "image/") {
			marken |= suche.MitAnhang
		}
	}
	s.schreib.Lock()
	defer s.schreib.Unlock()
	hash, err := s.legeAb(roh)
	if err != nil {
		return 0, err
	}
	kennung := n.Kennung
	if kennung == "" {
		kennung = hash
	}
	wurzel := n.Wurzel
	if wurzel == "" {
		wurzel = kennung
	}
	kopie := fmt.Sprintf("%d ", o.Konto)
	gruppe, strang := zahlAus(kopie+kennung), zahlAus(o.besitzer+"\x00"+wurzel)
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	liste := strings.Join(dateien, "\n")
	err = tx.QueryRow(`INSERT INTO mails (konto, ordner, uid, hash, datum, marken, groesse, gruppe, strang, betreff, von, an, cc, kennung, dateien)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING RETURNING id`,
		o.Konto, o.ID, uid, hash, datum.Unix(), marken, len(roh), gruppe, strang, n.Betreff, n.Von, n.An, n.Cc, n.Kennung, liste).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec("INSERT INTO texte VALUES (?,?)", id, n.Text); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.termineAus(o, n) // vor dem Index: wer die Mail findet, soll auch den Termin sehen
	s.geaendert = true
	s.index.Dazu(suche.Dok{ID: id, Attribut: suche.Attribut{Datum: datum.Unix(), Konto: o.Konto, Ordner: o.ID, Marken: marken,
		Groesse: uint32(len(roh)), Gruppe: uint64(gruppe)}, Text: n.Text, Betreff: n.Betreff, Von: n.Von, An: n.An + " " + n.Cc, Datei: liste})
	return id, nil
}

// frische überträgt die Attribute einer Mail aus der Datenbank in den Index.
// Aufrufer halten schreib.
func (s *Speicher) frische(id uint32) error {
	var a suche.Attribut
	var g int64
	err := s.db.QueryRow("SELECT konto, ordner, datum, marken, groesse, gruppe FROM mails WHERE id=?", id).
		Scan(&a.Konto, &a.Ordner, &a.Datum, &a.Marken, &a.Groesse, &g)
	if errors.Is(err, sql.ErrNoRows) {
		s.index.Weg(id)
		return nil
	}
	a.Gruppe = uint64(g)
	if err == nil {
		s.index.Setze(id, a)
	}
	return err
}

// setzeMarken schaltet Zustände an und aus.
func (s *Speicher) setzeMarken(ids []uint32, an, aus suche.Marke) error {
	s.schreib.Lock()
	defer s.schreib.Unlock()
	for _, id := range ids {
		if _, err := s.db.Exec("UPDATE mails SET marken=(marken|?)&~? WHERE id=?", an, aus, id); err != nil {
			return err
		}
		if err := s.frische(id); err != nil {
			return err
		}
	}
	return nil
}

// verschoben trägt den neuen Ort ein. Hat der Abgleich die Mail dort schon
// gefunden, verschwindet die alte Zeile.
func (s *Speicher) verschoben(id, ordner, uid uint32) error {
	s.schreib.Lock()
	defer s.schreib.Unlock()
	erg, err := s.db.Exec("UPDATE OR IGNORE mails SET ordner=?, uid=? WHERE id=?", ordner, uid, id)
	if err != nil {
		return err
	}
	if n, _ := erg.RowsAffected(); n == 0 {
		return s.loescheGesperrt([]uint32{id})
	}
	return s.frische(id)
}

func (s *Speicher) loesche(ids []uint32) error {
	s.schreib.Lock()
	defer s.schreib.Unlock()
	return s.loescheGesperrt(ids)
}

func (s *Speicher) loescheGesperrt(ids []uint32) error {
	for _, id := range ids {
		var hash string
		err := s.db.QueryRow("DELETE FROM mails WHERE id=? RETURNING hash", id).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		s.index.Weg(id)
		var noch bool
		if err := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM mails WHERE hash=?)", hash).Scan(&noch); err != nil {
			return err
		}
		if !noch {
			_ = os.Remove(s.rohPfad(hash))
		}
	}
	return nil
}

func (s *Speicher) ids(frage string, werte ...any) ([]uint32, error) {
	z, err := s.db.Query(frage, werte...)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	var aus []uint32
	for z.Next() {
		var id uint32
		if err := z.Scan(&id); err != nil {
			return nil, err
		}
		aus = append(aus, id)
	}
	return aus, z.Err()
}
