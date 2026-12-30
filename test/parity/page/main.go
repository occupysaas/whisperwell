// Command page writes docs/compat/parity.md. go generate ./test/parity runs it.
package main

import (
	"log"
	"os"

	"github.com/occupysaas/whisperwell/test/parity"
)

func main() {
	page, err := parity.Page("../..")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("../../docs/compat/parity.md", page, 0o644); err != nil {
		log.Fatal(err)
	}
}
