package client

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/NERanger/databay/internal/model"
	"github.com/NERanger/databay/internal/server"
)

func TestPushDedupAndPullReadThroughCache(t *testing.T) {
	srv, err := server.New(server.Config{
		DataDir: t.TempDir(),
		Version: "test",
		Auth:    server.AuthConfig{WriteTokens: []string{"tok"}},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer func() {
		ts.Close()
		_ = srv.Close()
	}()

	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "sensor.bin"), []byte("hello-databay-sensor-stream"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "video.mp4"), []byte("fake-mp4-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".DS_Store"), []byte("ignored"), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := t.TempDir()
	cl, err := New(Config{
		BaseURL:   ts.URL,
		Token:     "tok",
		CacheDir:  cacheDir,
		ChunkSize: 10, // force multi-chunk tus upload
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	dur := 42.5
	push1, err := cl.PushDir(ctx, "run_01", srcDir, PushOptions{
		Source:      "field",
		Device:      "rig_a",
		DurationSec: &dur,
		Quality:     model.QualityGold,
		Summary:     "Test push",
		Tags:        []string{"outdoor"},
		Facts:       map[string]any{"sensor_suite": "stereo_imu"},
	})
	if err != nil {
		t.Fatalf("PushDir #1: %v", err)
	}
	if push1.UploadedFiles != 2 || push1.SkippedFiles != 0 || push1.BytesUploaded != 41 {
		t.Fatalf("unexpected push1 result: %+v", push1)
	}
	if push1.Recording.DurationSec == nil || *push1.Recording.DurationSec != 42.5 || push1.Recording.Facts["sensor_suite"] != "stereo_imu" {
		t.Fatalf("client-supplied duration/facts did not persist: %+v", push1.Recording)
	}

	// Re-pushing identical directory must skip all blobs via HEAD dedup.
	push2, err := cl.PushDir(ctx, "run_01", srcDir, PushOptions{})
	if err != nil {
		t.Fatalf("PushDir #2: %v", err)
	}
	if push2.UploadedFiles != 0 || push2.SkippedFiles != 2 || push2.BytesUploaded != 0 || push2.BytesSkipped != 41 {
		t.Fatalf("expected 0 bytes re-uploaded on dedup, got %+v", push2)
	}

	// Pull #1 materializes into local cache.
	pull1, err := cl.Pull(ctx, "run_01", PullOptions{})
	if err != nil {
		t.Fatalf("Pull #1: %v", err)
	}
	if pull1.DownloadedFiles != 2 || pull1.CachedFiles != 0 || pull1.BytesDownloaded != 41 {
		t.Fatalf("unexpected pull1 result: %+v", pull1)
	}

	// Pull #2 hits local cache with 0 bytes downloaded.
	pull2, err := cl.Pull(ctx, "run_01", PullOptions{})
	if err != nil {
		t.Fatalf("Pull #2: %v", err)
	}
	if pull2.DownloadedFiles != 0 || pull2.CachedFiles != 2 || pull2.BytesDownloaded != 0 {
		t.Fatalf("expected cache hit on pull2, got %+v", pull2)
	}
}
