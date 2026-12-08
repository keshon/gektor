package main

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// gitInit turns the throwaway workspace into a committed repo for probe
// 19. Identity is passed per-command so the probe never depends on the
// operator's global git config.
func gitInit(ctx context.Context, dir string) error {
	for _, a := range [][]string{
		{"init"},
		{"add", "-A"},
		{"-c", "user.email=gektor-eval@localhost", "-c", "user.name=gektor-eval", "commit", "-qm", "seed"},
	} {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, a...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w: %s", a[0], err, strings.TrimSpace(string(out)))
		}
	}

	return nil
}

// copyTree copies src into dst, creating dst if needed.
func copyTree(src, dst string) error {
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return fmt.Errorf("seed %s does not exist", src)
	}

	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}

		in, err := os.Open(path)
		if err != nil {
			return err
		}

		defer in.Close()

		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}

		out, err := os.Create(target)
		if err != nil {
			return err
		}

		defer out.Close()

		_, err = io.Copy(out, in)

		return err
	})
}

func seedProbeWorkspace(p Probe, work string) error {
	if p.Seed != "" {
		if err := copyTree(p.Seed, work); err != nil {
			return fmt.Errorf("seed workspace: %w", err)
		}
	}

	if p.Generated != "" {
		files, err := generatedFixture(p.Generated)
		if err != nil {
			return err
		}

		for path, data := range files {
			target := filepath.Join(work, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}

			if err := os.WriteFile(target, data, 0600); err != nil {
				return err
			}
		}
	}

	return nil
}
