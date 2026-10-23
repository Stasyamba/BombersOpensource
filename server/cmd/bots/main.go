package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botclient"
)

func main() {
	capacity := 32
	if raw := os.Getenv("BOMBERS_BOTS_CAPACITY"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			log.Fatal(err)
		}
		capacity = value
	}
	catalog, err := botbehavior.LoadOrdinaryCatalog(os.Getenv("BOMBERS_BOT_CATALOG"))
	if err != nil {
		log.Fatal(err)
	}
	service, err := botclient.New(botclient.Config{Catalog: catalog, GameBaseURL: os.Getenv("BOMBERS_GAME_BASE_URL"), ControlToken: os.Getenv("BOMBERS_BOTS_CONTROL_TOKEN"), GameToken: os.Getenv("BOMBERS_BOTS_GAME_TOKEN"), Capacity: capacity})
	if err != nil {
		log.Fatal(err)
	}
	addr := os.Getenv("BOMBERS_BOTS_LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18103"
	}
	server := &http.Server{Addr: addr, Handler: service.Handler(), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	log.Printf("bot service on %s", addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
	service.Close()
}
