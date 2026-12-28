package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"mandalhisab/internal/importer"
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
	var files fs.FS
	if dir := os.Getenv("MANDAL_IMPORT_FILES"); dir != "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			log.Fatal(err)
		}
		defer root.Close()
		files = root.FS()
	}
	report, err := importer.Load(ctx, p, os.Stdin, files)
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(report); err != nil {
		log.Fatal(err)
	}
}
