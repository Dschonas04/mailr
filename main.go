// Mailr: E-Mail im Browser für mehrere IMAP-Postfächer, mit eigener
// Suchmaschine, Regeln und einem MCP-Zugang für KI-Assistenten.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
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
	s.Frei = []string{"/statisch/", "/healthz", "/mcp"} // MCP prüft eigene Schlüssel
	return a
}

func main() {
	demo := flag.Bool("demo", false, "mit Beispielmails starten, ohne echtes Postfach und ohne Anmeldung")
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
	sp, err := oeffneSpeicher(pfad)
	if err != nil {
		log.Fatal(err)
	}
	a := neueApp(ctx, sp, sso.NeuesSSO("Mailr", filepath.Join(pfad, "sso.json"), "MAILR_SSO_AUS"),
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
	konten, err := sp.konten("1")
	if err != nil {
		log.Fatal(err)
	}
	for _, k := range konten {
		a.ab.Starte(k)
	}
	go sp.laufend(ctx)

	srv := &http.Server{Addr: adresse, Handler: a.wege(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("Mailr %s lauscht auf %s", version, adresse)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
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
