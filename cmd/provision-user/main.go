package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/Juan-Barraza/refineryguard-core/internal/auth"
	"github.com/Juan-Barraza/refineryguard-core/internal/postgres"
)

func main() {
	username := flag.String("username", "", "Usuario nuevo")
	displayName := flag.String("name", "", "Nombre a mostrar")
	role := flag.String("role", "", "Rol de la cuenta, por ejemplo ADIN, WAREHOUSE o PROCUREMENT")
	email := flag.String("email", "", "Correo opcional")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := provision(ctx, *username, *displayName, *role, *email); err != nil {
		log.Print(err)
		os.Exit(1)
	}
	fmt.Println("Cuenta demo creada.")
}

func provision(ctx context.Context, username, displayName, role, email string) error {
	password := os.Getenv("AUTH_DEMO_PASSWORD")
	if password == "" {
		return fmt.Errorf("define AUTH_DEMO_PASSWORD en el entorno para crear la cuenta")
	}
	dsn := postgres.URLFromEnv()
	if dsn == "" {
		return fmt.Errorf("define DATABASE_URL para conectar a PostgreSQL")
	}
	var key []byte
	if email != "" {
		var err error
		key, err = auth.EmailKey(os.Getenv("AUTH_EMAIL_LOOKUP_KEY"))
		if err != nil {
			return err
		}
	}
	db, err := postgres.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	return auth.Provision(ctx, db, username, displayName, role, email, password, key)
}
