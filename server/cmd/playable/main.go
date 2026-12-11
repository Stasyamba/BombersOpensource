// Command playable starts the local PostgreSQL-backed browser slice.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

var buildVersion = "development"

func main() {
	if err := run(os.Args[1:], os.Stdout, playableDistributionProviders()); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, stdout io.Writer, providers app.DistributionProviders) error {
	if len(args) == 1 && args[0] == "--check-login-policy" {
		if _, err := nicknameLoginPolicy(providers); err != nil {
			return err
		}
		_, err := fmt.Fprintln(stdout, "bombasters-login-policy-ok-v1")
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	contentRoot := os.Getenv("BOMBERS_CONTENT_ROOT")
	if contentRoot == "" {
		contentRoot = ".."
	}
	telemetry := TelemetryOptions{Directory: os.Getenv("BOMBERS_TELEMETRY_DIR"), DiagnosticsToken: os.Getenv("BOMBERS_DIAGNOSTICS_TOKEN"), ServerVersion: os.Getenv("BOMBERS_BUILD_VERSION")}
	if telemetry.ServerVersion == "" {
		telemetry.ServerVersion = buildVersion
	}
	databaseURL := os.Getenv("DATABASE_URL")
	app, err := startSupervisor(ctx, func(ctx context.Context) (*runningApp, error) {
		return newGenerationWithDistribution(ctx, databaseURL, contentRoot, telemetry, providers)
	})
	if err != nil {
		return err
	}
	defer app.close()
	var handler http.Handler = app
	if directory := os.Getenv("BOMBERS_WEB_ROOT"); directory != "" {
		webRoot, err := os.OpenRoot(directory)
		if err != nil {
			return err
		}
		defer func() { _ = webRoot.Close() }()
		if _, err := webRoot.Stat("index.html"); err != nil {
			return fmt.Errorf("BOMBERS_WEB_ROOT must contain the built index.html: %w", err)
		}
		handler = withWeb(app, webRoot.FS())
	}
	addr := os.Getenv("BOMBERS_PLAYABLE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18102"
	}
	// These are connection-level limits for ordinary HTTP requests. The WS
	// handler clears the inherited deadlines only after a successful upgrade and
	// applies its own one-second write deadline per snapshot.
	s := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("playable slice on http://%s", listener.Addr())
	return serveHTTP(ctx, s, listener, app)
}
