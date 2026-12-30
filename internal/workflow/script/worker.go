package script

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/keshon/gektor/internal/subprocess"
)

func Serve(in io.Reader, out io.Writer) error {
	if err := subprocess.Limit(); err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(in, (128<<10)+1))
	if err != nil {
		return err
	}
	if len(raw) > 128<<10 {
		return fmt.Errorf("script request too large")
	}
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	value, err := Evaluate(ctx, req)
	if errors.Is(err, context.DeadlineExceeded) {
		_, writeErr := io.WriteString(out, subprocess.DeadlineSignal)
		return errors.Join(err, writeErr)
	}
	if err != nil {
		return err
	}
	_, err = out.Write(value)
	return err
}

func Execute(ctx context.Context, r Request) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		return "", err
	}
	data := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if len(data) > 128<<10 {
		return "", fmt.Errorf("script request too large")
	}
	return subprocess.Run(ctx, "internal-script-worker", data, 5*time.Second, 1<<20)
}
