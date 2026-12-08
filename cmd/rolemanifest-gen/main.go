package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

func main() {
	root := flag.String("root", ".", "repository root to write the generated role manifest into")
	flag.Parse()

	if err := rolemanifest.Write(*root); err != nil {
		fmt.Fprintf(os.Stderr, "rolemanifest-gen: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("rolemanifest-gen: wrote %s\n", rolemanifest.ManifestPath)
}
