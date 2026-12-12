package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/http/handlers"
	"github.com/Juan-Barraza/refineryguard-core/http/routers"
	"github.com/Juan-Barraza/refineryguard-core/internal/auth"
	"github.com/Juan-Barraza/refineryguard-core/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dsn := postgres.URLFromEnv()
	var db *pgxpool.Pool
	if dsn == "" {
		log.Print("PostgreSQL no está configurado; Core no estará listo.")
	} else {
		var err error
		db, err = postgres.Open(context.Background(), dsn)
		if err != nil {
			return err
		}
		defer db.Close()
	}

	emailKey, err := auth.EmailKey(os.Getenv("AUTH_EMAIL_LOOKUP_KEY"))
	if err != nil {
		log.Print("Login por correo deshabilitado: ", err)
	}
	var sessionService *auth.Service
	if db != nil {
		sessionService = auth.New(db, emailKey)
	}
	server := &http.Server{
		Addr: httpAddress(),
		Handler: routers.New(routers.Config{
			Database: db, Auth: sessionService, SecureCookie: secureCookie(), WebOrigin: os.Getenv("AUTH_WEB_ORIGIN"),
			WorkbookImport: handlers.NewWorkbookImport(dsn, os.Getenv("WORKBOOK_IMPORT_TOKEN")),
			AnalyticsURL:   os.Getenv("ANALYTICS_URL"), AnalyticsToken: os.Getenv("ANALYTICS_TOKEN"),
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       45 * time.Second,
		WriteTimeout:      180 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf("refineryguard-core listening on %s", server.Addr)
	return server.ListenAndServe()
}
