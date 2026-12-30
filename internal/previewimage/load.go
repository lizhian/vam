// Package previewimage fetches bounded, explicitly requested preview images.
// It has no dependency on the Markdown renderer or windowing framework.
package previewimage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	maxReferences = 8
	maxBytes      = 8 << 20
	maxPixels     = 16 << 20
)

// Batch records the first eight remote image references in document order.
// Adding a destination never sends a request.
type Batch struct{ urls []string }

func (b *Batch) Add(url string) {
	if len(b.urls) < maxReferences && (strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) {
		b.urls = append(b.urls, url)
	}
}

func (b Batch) Empty() bool { return len(b.urls) == 0 }

type Result struct {
	URL    string
	Pixels *image.RGBA
	ID     uint64
	Err    error
}

// Load returns independent results in order, notifying the caller from
// the worker thread. The bounded buffer lets the caller discard a cancelled
// batch without draining it. Duplicates share the first request.
func (b Batch) Load(ctx context.Context, notify func()) <-chan Result {
	results := make(chan Result, len(b.urls))
	go func() {
		defer close(results)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		client := &http.Client{Timeout: 15 * time.Second}
		for i, url := range b.urls {
			if ctx.Err() != nil {
				return
			}
			if slices.Contains(b.urls[:i], url) {
				continue
			}
			pixels, id, err := fetch(ctx, client, url)
			if ctx.Err() != nil {
				return
			}
			results <- Result{URL: url, Pixels: pixels, ID: id, Err: err}
			notify()
		}
	}()
	return results
}

func fetch(ctx context.Context, client *http.Client, url string) (*image.RGBA, uint64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("图片 HTTP %d", response.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(data) > maxBytes {
		return nil, 0, fmt.Errorf("图片超过 %d MiB", maxBytes>>20)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxPixels/config.Height {
		return nil, 0, fmt.Errorf("图片尺寸过大")
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	rgba := image.NewRGBA(image.Rect(0, 0, config.Width, config.Height))
	draw.Draw(rgba, rgba.Bounds(), im, im.Bounds().Min, draw.Src)
	hash := sha256.Sum256(data)
	return rgba, binary.LittleEndian.Uint64(hash[:8]), nil
}
