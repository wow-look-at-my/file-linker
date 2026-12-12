// main.go holds schema.

package main

import (
	_ "embed"
	"os"

	"github.com/wow-look-at-my/file-linker/cmd"
)

// The config defaults live only in this schema.
//
//go:embed config.schema.json
var schema []byte

func main() {
	if err := cmd.Execute(schema); err != nil {
		os.Exit(1)
	}
}
