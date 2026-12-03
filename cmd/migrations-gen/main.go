package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/jayyu-asl/OpenDataHub/internal/store/migrationsgen"
)

func main() {
	root := flag.String("root", ".", "repository root to write the generated migrations into")
	flag.Parse()

	if err := migrationsgen.Write(*root); err != nil {
		fmt.Fprintf(os.Stderr, "migrations-gen: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("migrations-gen: wrote %s\n", migrationsgen.GeneratedPath)
}
