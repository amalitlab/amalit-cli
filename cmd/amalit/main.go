package main

import (
	"os"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd"
)

func main() {
	os.Exit(cmd.Execute())
}
