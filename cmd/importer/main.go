package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/Juan-Barraza/refineryguard-core/internal/workbookimport"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		if err == flag.ErrHelp {
			return
		}
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("refineryguard-importer", flag.ContinueOnError)
	input := flags.String("file", "", "Ruta del archivo .xlsx")
	mappingPath := flags.String("mapping", "", "JSON opcional con nombres de hojas, filas de encabezado y columnas")
	validateOnly := flags.Bool("validate-only", false, "Valida y calcula el hash sin conexión a PostgreSQL")
	partial := flags.Bool("allow-partial", false, "Omite las cardinalidades del reto para validar fixtures sintéticas")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *input == "" || flags.NArg() != 0 {
		return fmt.Errorf("indica un archivo .xlsx con -file")
	}
	if *partial && !*validateOnly {
		return fmt.Errorf("-allow-partial se admite solo con -validate-only")
	}
	stream, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer stream.Close()

	prepared, err := workbookimport.Validate(stream, *input, workbookimport.ValidateOptions{
		MappingPath: *mappingPath, AllowPartial: *partial,
	})
	if err != nil {
		return err
	}
	report := prepared.Result()
	if !*validateOnly {
		report, err = prepared.Import(ctx, os.Getenv("DATABASE_URL"))
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}
