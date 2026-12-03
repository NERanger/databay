package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/NERanger/databay/internal/blob"
	"github.com/NERanger/databay/internal/model"
)

const defaultChunkSize = 8 * 1024 * 1024

// Client talks to a databay HTTP server and manages a local read-through cache.
type Client struct {
	baseURL    string
	token      string
	cacheDir   string
	chunkSize  int64
	httpClient *http.Client
}

// Config configures a Client.
type Config struct {
	BaseURL    string
	Token      string
	CacheDir   string
	ChunkSize  int64
	HTTPClient *http.Client
}

// New constructs a Client using env fallbacks when fields are empty.
func New(cfg Config) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(os.Getenv("DATABAY_URL")), "/")
	}
	if base == "" {
		return nil, errors.New("databay server URL is required (--url or DATABAY_URL)")
	}
	tok := strings.TrimSpace(cfg.Token)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("DATABAY_TOKEN"))
	}
	cacheDir := strings.TrimSpace(cfg.CacheDir)
	if cacheDir == "" {
		cacheDir = strings.TrimSpace(os.Getenv("DATABAY_CACHE_DIR"))
	}
	if cacheDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			cacheDir = filepath.Join(os.TempDir(), "databay-cache")
		} else {
			cacheDir = filepath.Join(home, ".cache", "databay")
		}
	}
	chunkSize := cfg.ChunkSize
	if chunkSize <= 0 {
		chunkSize = defaultChunkSize
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 0}
	}
	return &Client{
		baseURL:    base,
		token:      tok,
		cacheDir:   cacheDir,
		chunkSize:  chunkSize,
		httpClient: hc,
	}, nil
}

// PushOptions supplies optional initial metadata when pushing a directory.
type PushOptions struct {
	Source      string
	Device      string
	DurationSec *float64
	CapturedAt  string
	Quality     model.Quality
	Summary     string
	Tags        []string
	Facts       map[string]any
	Metrics     map[string]float64
	Metadata    map[string]any
}

// PushResult summarizes bytes uploaded vs skipped by blob deduplication.
type PushResult struct {
	Recording     *model.Recording `json:"recording"`
	UploadedFiles int              `json:"uploaded_files"`
	SkippedFiles  int              `json:"skipped_files"`
	BytesUploaded int64            `json:"bytes_uploaded"`
	BytesSkipped  int64            `json:"bytes_skipped"`
}

// PullOptions configures local materialization of a recording.
type PullOptions struct {
	DestDir          string
	IncludeArtifacts bool
}

// PullResult summarizes bytes downloaded vs served from local cache.
type PullResult struct {
	Dir             string           `json:"dir"`
	Recording       *model.Recording `json:"recording"`
	DownloadedFiles int              `json:"downloaded_files"`
	CachedFiles     int              `json:"cached_files"`
	BytesDownloaded int64            `json:"bytes_downloaded"`
}

func inferRole(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".mp4", ".mkv", ".mov", ".avi", ".webm":
		return "video"
	case ".wav", ".flac", ".mp3", ".aac", ".ogg":
		return "audio"
	case ".png", ".jpg", ".jpeg", ".webp", ".tiff":
		return "image"
	default:
		return "file"
	}
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	u := path
	if !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		u = c.baseURL + path
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

func decodeAPIError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	var payload map[string]string
	if json.Unmarshal(b, &payload) == nil && payload["error"] != "" {
		return fmt.Errorf("http %d: %s", resp.StatusCode, payload["error"])
	}
	msg := strings.TrimSpace(string(b))
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("http %d: %s", resp.StatusCode, msg)
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := c.newRequest(ctx, method, path, bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (c *Client) blobExists(ctx context.Context, sha string) (bool, error) {
	req, err := c.newRequest(ctx, http.MethodHead, "/api/v1/blobs/"+sha, nil)
	if err != nil {
		return false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	return false, fmt.Errorf("HEAD blob %s: unexpected status %d", sha, resp.StatusCode)
}

func (c *Client) uploadViaTus(ctx context.Context, filePath, filename, sha string, size int64) error {
	meta := fmt.Sprintf("filename %s,sha256 %s",
		base64.StdEncoding.EncodeToString([]byte(filename)),
		base64.StdEncoding.EncodeToString([]byte(sha)),
	)
	createReq, err := c.newRequest(ctx, http.MethodPost, "/api/v1/tus", nil)
	if err != nil {
		return err
	}
	createReq.Header.Set("Tus-Resumable", "1.0.0")
	createReq.Header.Set("Upload-Length", strconv.FormatInt(size, 10))
	createReq.Header.Set("Upload-Metadata", meta)

	createResp, err := c.httpClient.Do(createReq)
	if err != nil {
		return err
	}
	loc := createResp.Header.Get("Location")
	if createResp.StatusCode != http.StatusCreated && createResp.StatusCode != http.StatusOK {
		err := decodeAPIError(createResp)
		createResp.Body.Close()
		return err
	}
	createResp.Body.Close()

	// Zero-byte uploads complete on POST without PATCH.
	if size == 0 {
		return nil
	}
	if loc == "" {
		return errors.New("tus create missing Location header")
	}
	uploadURL, err := resolveLocation(c.baseURL, loc)
	if err != nil {
		return err
	}

	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	var offset int64
	const maxRetries = 3
	for offset < size {
		end := offset + c.chunkSize
		if end > size {
			end = size
		}
		chunkLen := end - offset

		var sent bool
		var lastErr error
		for attempt := 0; attempt < maxRetries; attempt++ {
			if _, seekErr := f.Seek(offset, io.SeekStart); seekErr != nil {
				return seekErr
			}
			patchReq, reqErr := c.newRequest(ctx, http.MethodPatch, uploadURL, io.LimitReader(f, chunkLen))
			if reqErr != nil {
				return reqErr
			}
			patchReq.ContentLength = chunkLen
			patchReq.Header.Set("Tus-Resumable", "1.0.0")
			patchReq.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
			patchReq.Header.Set("Content-Type", "application/offset+octet-stream")

			resp, doErr := c.httpClient.Do(patchReq)
			if doErr == nil {
				if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
					newOffStr := resp.Header.Get("Upload-Offset")
					resp.Body.Close()
					if newOffStr != "" {
						if parsed, pErr := strconv.ParseInt(newOffStr, 10, 64); pErr == nil {
							offset = parsed
						} else {
							offset = end
						}
					} else {
						offset = end
					}
					sent = true
					break
				}
				lastErr = decodeAPIError(resp)
				resp.Body.Close()
			} else {
				lastErr = doErr
			}

			// Query authoritative offset via HEAD before retrying.
			if srvOff, hErr := c.headTusOffset(ctx, uploadURL); hErr == nil {
				offset = srvOff
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 200 * time.Millisecond):
			}
		}
		if !sent {
			return fmt.Errorf("tus patch %s at offset %d failed: %w", filename, offset, lastErr)
		}
	}
	return nil
}

func (c *Client) headTusOffset(ctx context.Context, uploadURL string) (int64, error) {
	req, err := c.newRequest(ctx, http.MethodHead, uploadURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Tus-Resumable", "1.0.0")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return 0, fmt.Errorf("HEAD tus offset status %d", resp.StatusCode)
	}
	return strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
}

func resolveLocation(baseURL, loc string) (string, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	ref, err := url.Parse(loc)
	if err != nil {
		return "", err
	}
	return base.ResolveReference(ref).String(), nil
}

// PushDir hashes all top-level non-hidden files in dir, uploads missing blobs via tus,
// and commits the recording manifest.
func (c *Client) PushDir(ctx context.Context, id, dir string, opts PushOptions) (*PushResult, error) {
	if id == "" {
		id = filepath.Base(filepath.Clean(dir))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	res := &PushResult{}
	var files []model.FileEntry
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		digest, size, err := blob.HashFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("hash %s: %w", entry.Name(), err)
		}

		exists, err := c.blobExists(ctx, digest)
		if err != nil {
			return nil, err
		}
		if exists {
			res.SkippedFiles++
			res.BytesSkipped += size
		} else {
			if err := c.uploadViaTus(ctx, fullPath, entry.Name(), digest, size); err != nil {
				return nil, fmt.Errorf("upload %s: %w", entry.Name(), err)
			}
			res.UploadedFiles++
			res.BytesUploaded += size
		}

		files = append(files, model.FileEntry{
			Role:        inferRole(entry.Name()),
			Filename:    entry.Name(),
			SHA256:      digest,
			SizeBytes:   size,
			ContentType: mime.TypeByExtension(filepath.Ext(entry.Name())),
		})
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no regular files found in %s", dir)
	}

	var rec model.Recording
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/recordings/"+url.PathEscape(id)+"/commit", model.CommitRequest{
		Source:      opts.Source,
		Device:      opts.Device,
		DurationSec: opts.DurationSec,
		CapturedAt:  opts.CapturedAt,
		Quality:     opts.Quality,
		Summary:     opts.Summary,
		Tags:        opts.Tags,
		Facts:       opts.Facts,
		Metrics:     opts.Metrics,
		Metadata:    opts.Metadata,
		Files:       files,
	}, &rec)
	if err != nil {
		return nil, err
	}
	res.Recording = &rec
	return res, nil
}

// PushArtifact uploads filePath if missing and registers it as an artifact on recordingID.
func (c *Client) PushArtifact(ctx context.Context, recordingID, kind, name, filePath string, metadata map[string]any) (*model.Artifact, error) {
	if name == "" {
		name = filepath.Base(filePath)
	}
	digest, size, err := blob.HashFile(filePath)
	if err != nil {
		return nil, err
	}
	exists, err := c.blobExists(ctx, digest)
	if err != nil {
		return nil, err
	}
	if !exists {
		if err := c.uploadViaTus(ctx, filePath, name, digest, size); err != nil {
			return nil, err
		}
	}
	var art model.Artifact
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/recordings/"+url.PathEscape(recordingID)+"/artifacts", model.RegisterArtifactRequest{
		Kind:      kind,
		Name:      name,
		SHA256:    digest,
		SizeBytes: size,
		Metadata:  metadata,
	}, &art)
	if err != nil {
		return nil, err
	}
	return &art, nil
}

// Pull materializes a recording into DestDir (or the default read-through cache directory),
// skipping downloads for any file already present locally with a matching SHA-256.
func (c *Client) Pull(ctx context.Context, id string, opts PullOptions) (*PullResult, error) {
	rec, err := c.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	destDir := opts.DestDir
	if destDir == "" {
		destDir = filepath.Join(c.cacheDir, "recordings", rec.ID)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, err
	}

	res := &PullResult{
		Dir:       destDir,
		Recording: rec,
	}

	for _, f := range rec.Files {
		dstPath := filepath.Join(destDir, filepath.Base(f.Filename))
		cached, dlBytes, err := c.materializeBlob(ctx, f.SHA256, dstPath)
		if err != nil {
			return nil, fmt.Errorf("pull %s: %w", f.Filename, err)
		}
		if cached {
			res.CachedFiles++
		} else {
			res.DownloadedFiles++
			res.BytesDownloaded += dlBytes
		}
	}

	if opts.IncludeArtifacts {
		for _, a := range rec.Artifacts {
			artDir := filepath.Join(destDir, "artifacts", a.Kind)
			if err := os.MkdirAll(artDir, 0o755); err != nil {
				return nil, err
			}
			dstPath := filepath.Join(artDir, filepath.Base(a.Name))
			cached, dlBytes, err := c.materializeBlob(ctx, a.SHA256, dstPath)
			if err != nil {
				return nil, fmt.Errorf("pull artifact %s/%s: %w", a.Kind, a.Name, err)
			}
			if cached {
				res.CachedFiles++
			} else {
				res.DownloadedFiles++
				res.BytesDownloaded += dlBytes
			}
		}
	}

	return res, nil
}

func (c *Client) materializeBlob(ctx context.Context, expectedSHA, dstPath string) (cached bool, bytesDownloaded int64, err error) {
	if _, statErr := os.Stat(dstPath); statErr == nil {
		if curSHA, _, hErr := blob.HashFile(dstPath); hErr == nil && curSHA == expectedSHA {
			return true, 0, nil
		}
	}

	req, err := c.newRequest(ctx, http.MethodGet, "/api/v1/blobs/"+expectedSHA, nil)
	if err != nil {
		return false, 0, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, 0, decodeAPIError(resp)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".pull-*")
	if err != nil {
		return false, 0, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), resp.Body)
	if err != nil {
		return false, 0, err
	}
	if err := tmp.Close(); err != nil {
		return false, 0, err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expectedSHA {
		return false, 0, fmt.Errorf("sha256 mismatch: expected %s, got %s", expectedSHA, actual)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return false, 0, err
	}
	cleanup = false
	return false, n, nil
}

// Get retrieves full details for a recording.
func (c *Client) Get(ctx context.Context, id string) (*model.Recording, error) {
	var rec model.Recording
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/recordings/"+url.PathEscape(id), nil, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// List queries recordings matching filter.
func (c *Client) List(ctx context.Context, filter model.ListFilter) ([]model.Recording, error) {
	q := url.Values{}
	if filter.Query != "" {
		q.Set("query", filter.Query)
	}
	for _, t := range filter.Tags {
		q.Add("tag", t)
	}
	for _, t := range filter.AnyTags {
		q.Add("any_tag", t)
	}
	if filter.Source != "" {
		q.Set("source", filter.Source)
	}
	if filter.Device != "" {
		q.Set("device", filter.Device)
	}
	if filter.Quality != "" {
		q.Set("quality", string(filter.Quality))
	}
	if filter.IncludeBroken {
		q.Set("include_broken", "true")
	}
	if filter.HasArtifactKind != "" {
		q.Set("has_artifact_kind", filter.HasArtifactKind)
	}
	if filter.HasEventKind != "" {
		q.Set("has_event_kind", filter.HasEventKind)
	}
	if filter.MinDurationSec != nil {
		q.Set("min_duration_s", strconv.FormatFloat(*filter.MinDurationSec, 'f', -1, 64))
	}
	if filter.MaxDurationSec != nil {
		q.Set("max_duration_s", strconv.FormatFloat(*filter.MaxDurationSec, 'f', -1, 64))
	}
	for _, mf := range filter.MetricFilters {
		q.Add("metric", fmt.Sprintf("%s%s%v", mf.Key, mf.Op, mf.Value))
	}
	if filter.View != "" {
		q.Set("view", filter.View)
	}
	if filter.Limit > 0 {
		q.Set("limit", strconv.Itoa(filter.Limit))
	}
	if filter.Offset > 0 {
		q.Set("offset", strconv.Itoa(filter.Offset))
	}

	path := "/api/v1/recordings"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var resp struct {
		Recordings []model.Recording `json:"recordings"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Recordings, nil
}

// Annotate updates mutable annotations on id.
func (c *Client) Annotate(ctx context.Context, id string, req model.AnnotateRequest) (*model.Recording, error) {
	var rec model.Recording
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/recordings/"+url.PathEscape(id), req, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// AddEvent appends an event to recordingID.
func (c *Client) AddEvent(ctx context.Context, recordingID string, req model.AddEventRequest) (*model.Event, error) {
	var ev model.Event
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/recordings/"+url.PathEscape(recordingID)+"/events", req, &ev); err != nil {
		return nil, err
	}
	return &ev, nil
}

// ListViews returns all saved views.
func (c *Client) ListViews(ctx context.Context) ([]model.SavedView, error) {
	var resp struct {
		Views []model.SavedView `json:"views"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/views", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Views, nil
}

// SaveView creates or updates a named saved view.
func (c *Client) SaveView(ctx context.Context, view model.SavedView) (*model.SavedView, error) {
	var out model.SavedView
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/views/"+url.PathEscape(view.Name), view, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Stats retrieves catalog summary metrics.
func (c *Client) Stats(ctx context.Context) (*model.CatalogStats, error) {
	var out model.CatalogStats
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/stats", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
