package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/http/handlers"
	"github.com/Juan-Barraza/refineryguard-core/http/routers"
)

func main() {
	workbookImport := handlers.NewWorkbookImport(databaseURL(), os.Getenv("WORKBOOK_IMPORT_TOKEN"))
	server := &http.Server{
		Addr:              httpAddress(),
		Handler:           routers.New(workbookImport),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       45 * time.Second,
		WriteTimeout:      180 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf("refineryguard-core listening on %s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
