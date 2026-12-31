package conversation

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/keshon/gektor/internal/llm"
)

// SessionImage reads only frozen user attachments. A workspace file may have changed since the turn.
func (s Snapshot) SessionImage(ctx context.Context, sessions string, id string, full bool) (string, error) {
	path, err := llm.ResolveAttachment(llm.WithAttachments(ctx, s.History), id)
	if err != nil {
		return "", err
	}
	unavailable := fmt.Errorf("image unavailable")
	if sessions == "" || !userImage(s.History, path) {
		return "", unavailable
	}
	root := filepath.Join(filepath.Dir(sessions), "images")
	name, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(name) {
		return "", unavailable
	}
	file, err := os.OpenInRoot(root, name)
	if err != nil {
		return "", unavailable
	}
	defer file.Close()
	if full {
		src, err := llm.EncodeImage(file, name)
		if err != nil {
			return "", unavailable
		}
		return src, nil
	}
	if err := llm.ValidateImageFile(file, name); err != nil {
		return "", unavailable
	}
	cfg, _, err := image.DecodeConfig(io.LimitReader(file, llm.MaxImageBytes))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 32_000_000 {
		return "", unavailable
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", unavailable
	}
	src, _, err := image.Decode(io.LimitReader(file, llm.MaxImageBytes))
	if err != nil {
		return "", unavailable
	}
	const edge = 420
	size := max(edge, cfg.Width, cfg.Height)
	if size > edge {
		dst := image.NewRGBA(image.Rect(0, 0, max(1, cfg.Width*edge/size), max(1, cfg.Height*edge/size)))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = dst
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func userImage(history []llm.Message, path string) bool {
	for _, m := range history {
		if m.Role != llm.RoleUser || m.Runtime == llm.RuntimeRecalledMemory {
			continue
		}
		if m.Harness == "" && !strings.HasPrefix(m.Content, llm.HarnessPrefix) && slices.Contains(m.Images, path) {
			return true
		}
	}
	return false
}
