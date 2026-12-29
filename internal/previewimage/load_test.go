package previewimage

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func smallImage(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 2, 1))
	im.SetRGBA(0, 0, color.RGBA{R: 235, G: 31, B: 48, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPreviewImageResponseLimitsAndIdentity(t *testing.T) {
	pixel := smallImage(t)
	huge := bytes.Clone(pixel)
	binary.BigEndian.PutUint32(huge[16:], 4097)
	binary.BigEndian.PutUint32(huge[20:], 4096)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Write(pixel)
		case "/jpeg":
			_ = jpeg.Encode(w, image.NewRGBA(image.Rect(0, 0, 2, 1)), nil)
		case "/gif":
			_ = gif.Encode(w, image.NewRGBA(image.Rect(0, 0, 2, 1)), nil)
		case "/invalid":
			w.Write([]byte("not an image"))
		case "/huge":
			w.Write(huge)
		case "/oversize":
			w.Write(make([]byte, (8<<20)+1))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer server.Close()
	ctx := t.Context()
	a, id, err := fetch(ctx, server.Client(), server.URL+"/ok")
	if err != nil {
		t.Fatal(err)
	}
	_, repeat, err := fetch(ctx, server.Client(), server.URL+"/ok")
	if err != nil || id == 0 || id != repeat || a.Rect.Dx() != 2 || a.Rect.Dy() != 1 || a.Stride != 8 || !bytes.Equal(a.Pix[:4], []byte{235, 31, 48, 255}) {
		t.Errorf("decoded image: %+v, ids %d and %d, %v", a, id, repeat, err)
	}
	for _, format := range []string{"/gif", "/jpeg"} {
		im, _, err := fetch(ctx, server.Client(), server.URL+format)
		if err != nil || im.Rect.Dx() != 2 || im.Rect.Dy() != 1 {
			t.Errorf("%s: %v", format, err)
		}
	}
	for _, tc := range []struct{ path, part string }{
		{"/invalid", ""}, {"/error", "404"}, {"/oversize", "8 MiB"}, {"/huge", "尺寸过大"},
	} {
		if _, _, err := fetch(ctx, server.Client(), server.URL+tc.path); err == nil || !strings.Contains(err.Error(), tc.part) {
			t.Errorf("%s: %v", tc.path, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := fetch(cancelled, server.Client(), server.URL+"/ok"); err == nil {
		t.Error("accepted cancelled request")
	}
}

func TestBatchEnforcesReferenceBudgetWithoutReplayingDuplicates(t *testing.T) {
	var calls atomic.Int32
	pixel := smallImage(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/error" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write(pixel)
	}))
	defer server.Close()
	var b Batch
	for _, url := range []string{"", "/file", "file:///secret", "data:image/png,...", "//example.invalid"} {
		b.Add(url)
	}
	if !b.Empty() {
		t.Fatal("accepted a non-HTTP image")
	}
	for _, path := range []string{"/error", "/a", "/a", "/b", "/c", "/d", "/e", "/f", "/too-many"} {
		b.Add(server.URL + path)
	}
	if b.Empty() || calls.Load() != 0 {
		t.Fatal("adding references started a request")
	}
	var notified int
	var got []string
	for r := range b.Load(t.Context(), func() { notified++ }) {
		path := strings.TrimPrefix(r.URL, server.URL)
		got = append(got, path)
		if path == "/error" {
			if r.Err == nil || r.Pixels != nil {
				t.Errorf("bad status accepted: %+v", r)
			}
		} else if r.Err != nil || r.Pixels == nil || r.ID == 0 {
			t.Errorf("missing decoded image: %+v", r)
		}
	}
	if strings.Join(got, ",") != "/error,/a,/b,/c,/d,/e,/f" || notified != 7 || calls.Load() != 7 {
		t.Errorf("results %q, notifications %d, requests %d", got, notified, calls.Load())
	}
}

func TestBatchCancelsInFlightAndQueuedWork(t *testing.T) {
	started := make(chan struct{})
	stop := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	defer server.Close()
	defer close(stop)
	var b Batch
	b.Add(server.URL + "/slow")
	b.Add(server.URL + "/later")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	results := b.Load(ctx, func() { t.Error("worker published after cancellation") })
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	if _, ok := <-results; ok || calls.Load() != 1 {
		t.Fatalf("cancelled batch returned result=%t after %d requests", ok, calls.Load())
	}
}
