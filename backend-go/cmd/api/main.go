package main

import (
	"context"
	"errors"
	"log"
	"mandalhisab/internal/httpapi"
	"mandalhisab/internal/jobs"
	"mandalhisab/internal/postgres"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	opts, err := options(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	pusher, err := firebase(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	p, err := postgres.Open(ctx, os.Getenv("MANDAL_DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	addr := os.Getenv("MANDAL_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	srv := http.Server{Addr: addr, Handler: httpapi.NewWith(p, opts), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("listening on %s", listener.Addr())
	working := make(chan struct{})
	go func() {
		defer close(working)
		jobs.Worker{Pool: p, Push: pusher}.Run(ctx)
	}()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	select {
	case err = <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err = srv.Shutdown(deadline); err != nil {
			log.Print(err)
		}
		<-working
	}
}
