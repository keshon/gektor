// Command eval scores agent runs against frozen workspace, tool and answer criteria.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/keshon/gektor/internal/capabilities/documents"
	"github.com/keshon/gektor/internal/workflow/script"
)

func main() {
	if len(os.Args) > 2 && os.Args[1] == "workflow" && os.Args[2] == "internal-document-worker" {
		if err := documents.Serve(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		return
	}

	if len(os.Args) > 2 && os.Args[1] == "workflow" && os.Args[2] == "internal-script-worker" {
		if err := script.Serve(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runEvaluation(ctx)
	stop()
	os.Exit(code)
}
