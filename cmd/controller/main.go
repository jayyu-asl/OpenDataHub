package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("controller", flag.ContinueOnError)
	configPath := flags.String("config", "", "path to the Manager configuration file")
	showVersion := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(args); err != nil {
		return 2
	}

	if *showVersion {
		fmt.Fprintln(os.Stdout, version.Line("controller"))
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err := app.Run(ctx, app.Options{ConfigPath: *configPath})
	if err == nil {
		return 0
	}

	var refusal app.Refusal
	if errors.As(err, &refusal) {
		fmt.Fprintf(os.Stderr, "controller: refusing to start: %s\n", refusal.Reason)
		return 2
	}

	fmt.Fprintf(os.Stderr, "controller: %v\n", err)
	return 1
}
