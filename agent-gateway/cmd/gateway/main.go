package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/whippet/agent-gateway"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	key, err := base64.StdEncoding.DecodeString(os.Getenv("GATEWAY_ENCRYPTION_KEY"))
	if err != nil {
		return errors.New("GATEWAY_ENCRYPTION_KEY must be base64")
	}
	app, err := gateway.Open(ctx, gateway.Config{
		DatabaseURL: os.Getenv("GATEWAY_DATABASE_URL"), AdminToken: os.Getenv("GATEWAY_ADMIN_TOKEN"),
		EncryptionKey: key, AdminOrigin: os.Getenv("GATEWAY_ADMIN_ORIGIN"),
	})
	if err != nil {
		return err
	}
	defer app.Close()
	addr := os.Getenv("GATEWAY_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	handler := app.Handler()
	if dir := os.Getenv("GATEWAY_ADMIN_DIR"); dir != "" {
		index, err := os.Stat(filepath.Join(dir, "index.html"))
		if err != nil || !index.Mode().IsRegular() {
			return errors.New("GATEWAY_ADMIN_DIR must contain a built admin index.html")
		}
		mux := http.NewServeMux()
		mux.Handle("/v1/", handler)
		mux.Handle("/healthz", handler)
		mux.Handle("/", http.FileServer(http.Dir(dir)))
		handler = mux
	}
	server := &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 75 * time.Second, IdleTimeout: 60 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	log.Printf("gateway: listening on %s", addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			return err
		}
		return nil
	}
}
