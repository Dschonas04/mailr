// Mailr: E-Mail im Browser für mehrere IMAP-Postfächer, mit eigener
// Suchmaschine, Regeln und einem MCP-Zugang für KI-Assistenten.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Dschonas04/baukasten/sso"
	"github.com/Dschonas04/baukasten/web"
)

// version wird beim Bau gesetzt: -ldflags "-X main.version=v0.1.0".
var version = "entwicklung"

func neueApp(ctx context.Context, sp *Speicher, s *sso.SSO, ki *KI) *App {
	a := &App{sp: sp, ver: &Verteiler{}, sso: s, ki: ki, v: Vorlagen{web.LadeVorlagen(webDateien, nil)}}
	a.ab = neuerAbgleich(ctx, sp, a.ver)
	a.ab.nachNeu = a.neueMails
	s.KontoWeg = a.kontoWeg
	s.Frei = []string{"/statisch/", "/healthz", "/mcp", "/abo/"} // MCP und Abo prüfen eigene Schlüssel
	return a
}

// nurMitToken lässt nur das eigene Fenster herein. Ohne diese Schranke könnte
// jedes Programm und jede Person auf dem Rechner die Post lesen. MCP prüft
// eigene Schlüssel.
func nurMitToken(token string, n http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Mailr-Lokal")), []byte(token)) != 1 {
			http.Error(w, "Diese Post öffnet nur das Programm Mailr", http.StatusForbidden)
			return
		}
		n.ServeHTTP(w, r)
	})
}

func main() {
	demo := flag.Bool("demo", false, "mit Beispielmails starten, ohne echtes Postfach und ohne Anmeldung")
	lokal := flag.Bool("lokal", false, "für das Programm auf dem Schreibtisch: nur dieser Rechner, nur mit MAILR_LOKAL_TOKEN")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pfad, adresse := web.Umgebung("MAILR_DATEN", "./daten"), ":"+web.Umgebung("MAILR_PORT", "8460")
	if *demo {
		// Ohne Anmeldung nur auf dem eigenen Rechner lauschen
		adresse = "127.0.0.1" + adresse
		tmp, err := os.MkdirTemp("", "mailr-demo-")
		if err != nil {
			log.Fatal(err)
		}
		defer os.RemoveAll(tmp)
		pfad = tmp
		_ = os.Setenv("MAILR_SSO_AUS", "1")
	}
	token := os.Getenv("MAILR_LOKAL_TOKEN")
	if *lokal {
		if len(token) < 32 {
			log.Fatal("MAILR_LOKAL_TOKEN fehlt oder ist zu kurz")
		}
		adresse = "127.0.0.1" + adresse
		_ = os.Setenv("MAILR_SSO_AUS", "1") // statt der Anmeldung gilt der Schlüssel des Fensters
		// Endet das Fenster, auch durch einen Absturz, schließt sich die Eingabe.
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}
	sp, err := oeffneSpeicher(pfad)
	if err != nil {
		log.Fatal(err)
	}
	zugang := sso.NeuesSSO("Mailr", filepath.Join(pfad, "sso.json"), "MAILR_SSO_AUS")
	// SSO ist hier ein Angebot: mit eigenem Konto zuerst Benutzername und Passwort.
	zugang.MaskeZuerst = true
	a := neueApp(ctx, sp, zugang,
		neueKI(web.Umgebung("MAILR_KI_ADRESSE", ""), web.Umgebung("MAILR_KI_MODELL", ""), web.Umgebung("MAILR_KI_SCHLUESSEL", "")))
	if *demo {
		k, err := starteDemo(ctx, "lokal")
		if err == nil {
			err = sp.speichereKonto(&k)
		}
		if err != nil {
			log.Fatal(err)
		}
	}
	nurEntfernte.Store(!*lokal && !*demo)
	konten, err := sp.konten("1")
	if err != nil {
		log.Fatal(err)
	}
	for _, k := range konten {
		a.ab.Starte(k)
	}
	go sp.laufend(ctx)
	go sp.termineNachtragen(ctx)

	h := a.wege()
	if *lokal {
		a.lokal = true
		h = nurMitToken(token, h)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	l, err := net.Listen("tcp", adresse)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Mailr %s lauscht auf %s", version, l.Addr())
	if *lokal {
		fmt.Printf("MAILR-BEREIT %d\n", l.Addr().(*net.TCPAddr).Port)
	}
	go func() {
		if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	ende, abbruch := context.WithTimeout(context.Background(), 10*time.Second)
	defer abbruch()
	_ = srv.Shutdown(ende)
	a.ab.wartet.Wait()
	if err := sp.Zu(); err != nil {
		log.Printf("Beenden: %v", err)
	}
}
