//go:build ignore

// Build_UpdateProbe.ps1 includes only the shared updater and this entry
// point. No player initialization, audio runtime or preferences are linked.
package main

import (
	"context"
	"os"
	"time"
)

func main() {
	key, err := pinnedUpdateKey()
	if err != nil {
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 145*time.Second)
	line, err := runProbe(ctx, os.Args[1:], updateClient(true), key)
	cancel()
	if err != nil {
		os.Exit(1)
	}
	if _, err = os.Stdout.Write(line); err != nil {
		os.Exit(1)
	}
}
