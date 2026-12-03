package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const enrollmentRefusal = "enrollment_unavailable"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	showVersion := flags.Bool("version", false, "print the version and exit")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: agent [--version] run")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}

	if *showVersion {
		fmt.Fprintln(os.Stdout, version.Line("agent"))
		return 0
	}

	rest := flags.Args()
	if len(rest) == 0 {
		flags.Usage()
		return 2
	}

	switch rest[0] {
	case "run":
		fmt.Fprintf(os.Stderr, "agent: refusing to start: %s\n", enrollmentRefusal)
		return 2
	default:
		fmt.Fprintf(os.Stderr, "agent: unknown command %s\n", rest[0])
		return 2
	}
}
