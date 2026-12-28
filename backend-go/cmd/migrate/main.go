package main

import (
	"context"
	"log"
	"mandalhisab/db"
	"mandalhisab/internal/postgres"
	"os"
)

func main() {
	ctx := context.Background()
	p, err := postgres.Open(ctx, os.Getenv("MANDAL_DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer p.Close()
	if err = db.Migrate(ctx, p); err != nil {
		log.Fatal(err)
	}
	log.Print("schema is up to date")
}
