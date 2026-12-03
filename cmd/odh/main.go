package main

import (
	"fmt"
	"os"

	"github.com/jayyu-asl/OpenDataHub/internal/cli"
)

func main() {
	if err := cli.Execute(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "odh: %v\n", err)
		os.Exit(1)
	}
}
