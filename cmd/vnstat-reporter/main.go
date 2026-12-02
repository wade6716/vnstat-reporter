package main

import (
	"os"
	_ "time/tzdata"

	"github.com/wade6716/vnstat-reporter/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
