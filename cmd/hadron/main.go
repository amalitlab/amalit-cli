package main

import (
	"os"

	"github.com/amalitlab/hadron-cli/internal/cmd"
)

func main() {
	os.Exit(cmd.Execute())
}
