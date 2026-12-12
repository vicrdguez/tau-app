package main

import (
	"flag"
	"fmt"
	"os"

	"tau/go/internal/app"
)

// Set by the native package with -ldflags "-X main.assetsDir=…".
var assetsDir string

func main() {
	demo := flag.Bool("demo", false, "start from the offline demo fixture")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if os.Getenv("TAU_ASSETS") == "" && assetsDir != "" {
		if err := os.Setenv("TAU_ASSETS", assetsDir); err != nil {
			fatal(err)
		}
	}
	if err := app.Launch(*demo); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "tau Go:", err)
	os.Exit(1)
}
