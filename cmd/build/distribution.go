package main

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/keshon/gektor/internal/release"
)

func distribution(ctx context.Context, root string) error {
	for _, key := range []string{"GOOS", "GOARCH"} {
		expected := runtime.GOOS
		if key == "GOARCH" {
			expected = runtime.GOARCH
		}
		if value := os.Getenv(key); value != "" && value != expected {
			return fmt.Errorf("dist builds for this host; unset %s=%s first", key, value)
		}
	}
	outputs, err := release.Build(ctx, release.Options{
		Root: root, Target: runtime.GOOS + "-" + runtime.GOARCH, LocalZIP: true, Log: os.Stdout,
	})
	if err != nil {
		return err
	}
	for _, output := range outputs {
		fmt.Println(output)
	}
	return nil
}
