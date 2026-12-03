package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/NERanger/databay/internal/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	srv, err := New(Config{
		DataDir: t.TempDir(),
		Version: "test",
		Auth: AuthConfig{
			ReadTokens:  []string{"read-secret"},
			WriteTokens: []string{"write-secret"},
		},
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Close()
	})
	return ts, srv
}

func doReq(t *testing.T, method, url, token string, headers map[string]string, body []byte) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, url, err)
	}
	return resp
}

func TestAuthAndOriginGuards(t *testing.T) {
	if err := ValidateBindSecurity("0.0.0.0:8770", AuthConfig{}); err == nil {
		t.Fatal("expected ValidateBindSecurity to reject 0.0.0.0 without auth")
	}
	if err := ValidateBindSecurity("127.0.0.1:8770", AuthConfig{}); err != nil {
		t.Fatalf("expected loopback bind without auth to be allowed: %v", err)
	}

	ts, _ := newTestServer(t)

	// Unauthenticated healthz succeeds.
	resp := doReq(t, http.MethodGet, ts.URL+"/healthz", "", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", resp.StatusCode)
	}

	// Missing token -> 401.
	resp = doReq(t, http.MethodGet, ts.URL+"/api/v1/recordings", "", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Read token on write endpoint -> 403.
	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/recordings/r1/commit", "read-secret", map[string]string{"Content-Type": "application/json"}, []byte(`{}`))
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on write with read token, got %d", resp.StatusCode)
	}

	// Disallowed Origin on /mcp -> 403.
	resp = doReq(t, http.MethodPost, ts.URL+"/mcp", "read-secret", map[string]string{
		"Origin":       "https://evil.example",
		"Content-Type": "application/json",
	}, []byte(`{}`))
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on bad Origin, got %d", resp.StatusCode)
	}
}

func TestWebUIRoutesAndRoleHeader(t *testing.T) {
	ts, _ := newTestServer(t)

	// Static Web UI shell and assets are reachable without bearer token and expose no data.
	resp := doReq(t, http.MethodGet, ts.URL+"/", "", nil, nil)
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET / Content-Type = %q", resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(string(bodyBytes), "/assets/app.js") {
		t.Fatalf("GET / missing /assets/app.js reference")
	}

	resp = doReq(t, http.MethodGet, ts.URL+"/assets/app.js", "", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /assets/app.js status = %d, want 200", resp.StatusCode)
	}

	// Unknown routes must still 404 rather than falling back to index HTML.
	for _, unknown := range []string{"/api/v1/does-not-exist", "/unknown-path"} {
		resp = doReq(t, http.MethodGet, ts.URL+unknown, "read-secret", nil, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", unknown, resp.StatusCode)
		}
	}

	// X-Databay-Role header reflects authenticated role and is absent on 401.
	resp = doReq(t, http.MethodGet, ts.URL+"/api/v1/stats", "", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("X-Databay-Role") != "" {
		t.Fatalf("unauthenticated stats status=%d role=%q", resp.StatusCode, resp.Header.Get("X-Databay-Role"))
	}

	resp = doReq(t, http.MethodGet, ts.URL+"/api/v1/stats", "read-secret", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Databay-Role") != "read" {
		t.Fatalf("read token stats status=%d role=%q", resp.StatusCode, resp.Header.Get("X-Databay-Role"))
	}

	resp = doReq(t, http.MethodGet, ts.URL+"/api/v1/stats", "write-secret", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Databay-Role") != "write" {
		t.Fatalf("write token stats status=%d role=%q", resp.StatusCode, resp.Header.Get("X-Databay-Role"))
	}

	// Loopback no-auth server advertises write role.
	noAuthSrv, err := New(Config{DataDir: t.TempDir(), Version: "test"})
	if err != nil {
		t.Fatalf("server.New no-auth: %v", err)
	}
	noAuthTS := httptest.NewServer(noAuthSrv.Handler())
	defer func() {
		noAuthTS.Close()
		_ = noAuthSrv.Close()
	}()
	resp = doReq(t, http.MethodGet, noAuthTS.URL+"/api/v1/stats", "", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Databay-Role") != "write" {
		t.Fatalf("loopback no-auth stats status=%d role=%q", resp.StatusCode, resp.Header.Get("X-Databay-Role"))
	}
}

func TestTusResumableUploadCommitRangeDownloadAndMCP(t *testing.T) {
	ts, _ := newTestServer(t)

	payload := []byte("0123456789abcdef-databay-resumable-payload-end")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	// 1. Blob doesn't exist yet -> 404.
	resp := doReq(t, http.MethodHead, ts.URL+"/api/v1/blobs/"+digest, "read-secret", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing blob, got %d", resp.StatusCode)
	}

	// 2. Create tus upload with sha256 metadata.
	meta := fmt.Sprintf("filename %s,sha256 %s",
		base64.StdEncoding.EncodeToString([]byte("data.bin")),
		base64.StdEncoding.EncodeToString([]byte(digest)),
	)
	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/tus", "write-secret", map[string]string{
		"Tus-Resumable":   "1.0.0",
		"Upload-Length":   strconv.Itoa(len(payload)),
		"Upload-Metadata": meta,
	}, nil)
	loc := resp.Header.Get("Location")
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || loc == "" {
		t.Fatalf("tus POST failed: status=%d location=%q", resp.StatusCode, loc)
	}

	// 3. Upload first chunk via PATCH.
	split := 16
	resp = doReq(t, http.MethodPatch, loc, "write-secret", map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": "0",
		"Content-Type":  "application/offset+octet-stream",
	}, payload[:split])
	off := resp.Header.Get("Upload-Offset")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || off != strconv.Itoa(split) {
		t.Fatalf("tus PATCH #1 failed: status=%d offset=%q", resp.StatusCode, off)
	}

	// 4. Resume via HEAD check.
	resp = doReq(t, http.MethodHead, loc, "write-secret", map[string]string{
		"Tus-Resumable": "1.0.0",
	}, nil)
	off = resp.Header.Get("Upload-Offset")
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || off != strconv.Itoa(split) {
		t.Fatalf("tus HEAD failed: status=%d offset=%q", resp.StatusCode, off)
	}

	// 5. Upload final chunk via PATCH; PreFinishResponseCallback promotes blob.
	resp = doReq(t, http.MethodPatch, loc, "write-secret", map[string]string{
		"Tus-Resumable": "1.0.0",
		"Upload-Offset": strconv.Itoa(split),
		"Content-Type":  "application/offset+octet-stream",
	}, payload[split:])
	promoted := resp.Header.Get("X-Databay-SHA256")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || promoted != digest {
		t.Fatalf("tus PATCH #2 failed: status=%d promoted=%q", resp.StatusCode, promoted)
	}

	// 6. Blob now deduplicated via HEAD.
	resp = doReq(t, http.MethodHead, ts.URL+"/api/v1/blobs/"+digest, "read-secret", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 after blob promotion, got %d", resp.StatusCode)
	}

	// 7. Range GET on blob.
	resp = doReq(t, http.MethodGet, ts.URL+"/api/v1/blobs/"+digest, "read-secret", map[string]string{
		"Range": "bytes=17-23",
	}, nil)
	part, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(part) != "databay" {
		t.Fatalf("Range GET failed: status=%d body=%q", resp.StatusCode, string(part))
	}

	// 8. Commit recording referencing the uploaded blob.
	commitBody, _ := json.Marshal(model.CommitRequest{
		Source:  "field",
		Device:  "sensor_rig",
		Quality: model.QualityUsable,
		Summary: "Initial test recording",
		Tags:    []string{"smoke"},
		Files: []model.FileEntry{
			{Role: "data", Filename: "data.bin", SHA256: digest, SizeBytes: int64(len(payload))},
		},
	})
	resp = doReq(t, http.MethodPost, ts.URL+"/api/v1/recordings/rec_01/commit", "write-secret", map[string]string{
		"Content-Type": "application/json",
	}, commitBody)
	respBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("commit failed: status=%d body=%s", resp.StatusCode, string(respBody))
	}

	// 9. Connect official Go MCP StreamableClientTransport with Bearer token.
	httpClient := &http.Client{
		Transport: bearerTransport{token: "write-secret", base: http.DefaultTransport},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("mcp Connect: %v", err)
	}
	defer session.Close()

	toolsRes, err := session.ListTools(context.Background(), nil)
	if err != nil || len(toolsRes.Tools) != 8 {
		t.Fatalf("ListTools expected 8 tools, got %d err=%v", len(toolsRes.Tools), err)
	}

	// Verify initialize exposes non-empty instructions.
	initResp := doReq(t, http.MethodPost, ts.URL+"/mcp", "read-secret", map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json, text/event-stream",
	}, []byte(`{"jsonrpc":"2.0","id":99,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"init-check","version":"1.0"}}}`))
	initBody, _ := io.ReadAll(initResp.Body)
	initResp.Body.Close()
	if initResp.StatusCode != http.StatusOK || !strings.Contains(string(initBody), `"instructions"`) || !strings.Contains(string(initBody), "prepare_upload") {
		t.Fatalf("initialize missing instructions: status=%d body=%s", initResp.StatusCode, string(initBody))
	}

	// Verify get_recording returns download_urls and pull_command.
	getRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "get_recording",
		Arguments: map[string]any{"id": "rec_01"},
	})
	if err != nil || getRes.IsError {
		t.Fatalf("MCP get_recording failed: err=%v res=%+v", err, getRes)
	}
	getBytes, _ := json.Marshal(getRes.StructuredContent)
	if !strings.Contains(string(getBytes), ts.URL+"/api/v1/blobs/"+digest) || !strings.Contains(string(getBytes), "databay pull rec_01") {
		t.Fatalf("get_recording missing download_urls or pull_command: %s", string(getBytes))
	}

	// Verify prepare_upload splits existing vs missing blobs and never leaks raw tokens.
	missingDigest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	prepRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "prepare_upload",
		Arguments: map[string]any{
			"recording_id": "rec_02",
			"files": []map[string]any{
				{"filename": "data.bin", "sha256": digest, "size_bytes": len(payload), "role": "file"},
				{"filename": "new.bin", "sha256": missingDigest, "size_bytes": 128, "role": "file"},
			},
		},
	})
	if err != nil || prepRes.IsError {
		t.Fatalf("MCP prepare_upload failed: err=%v res=%+v", err, prepRes)
	}
	prepBytes, _ := json.Marshal(prepRes.StructuredContent)
	prepStr := string(prepBytes)
	if strings.Contains(prepStr, "write-secret") || strings.Contains(prepStr, "read-secret") {
		t.Fatalf("prepare_upload leaked auth token: %s", prepStr)
	}
	var prepOut struct {
		BaseURL        string `json:"base_url"`
		TusEndpoint    string `json:"tus_endpoint"`
		CommitEndpoint string `json:"commit_endpoint"`
		DedupSkipped   []struct {
			Filename string `json:"filename"`
		} `json:"dedup_skipped"`
		MissingFiles []struct {
			Filename       string `json:"filename"`
			UploadMetadata string `json:"upload_metadata"`
		} `json:"missing_files"`
	}
	if err := json.Unmarshal(prepBytes, &prepOut); err != nil {
		t.Fatalf("unmarshal prepare_upload output: %v", err)
	}
	if prepOut.BaseURL != ts.URL || prepOut.TusEndpoint != ts.URL+"/api/v1/tus" || len(prepOut.DedupSkipped) != 1 || prepOut.DedupSkipped[0].Filename != "data.bin" || len(prepOut.MissingFiles) != 1 || prepOut.MissingFiles[0].Filename != "new.bin" || prepOut.MissingFiles[0].UploadMetadata == "" {
		t.Fatalf("unexpected prepare_upload output: %+v", prepOut)
	}

	// Verify commit_recording via MCP commits a new recording referencing an uploaded blob.
	commitRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "commit_recording",
		Arguments: map[string]any{
			"id":      "rec_02",
			"source":  "mcp",
			"summary": "Committed via MCP",
			"files": []map[string]any{
				{"role": "file", "filename": "data.bin", "sha256": digest, "size_bytes": len(payload)},
			},
		},
	})
	if err != nil || commitRes.IsError {
		t.Fatalf("MCP commit_recording failed: err=%v res=%+v", err, commitRes)
	}

	callRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_recordings",
		Arguments: map[string]any{"tags": []string{"smoke"}},
	})
	if err != nil || callRes.IsError {
		t.Fatalf("MCP list_recordings failed: err=%v res=%+v", err, callRes)
	}

	annRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "annotate_recording",
		Arguments: map[string]any{
			"id":       "rec_01",
			"add_tags": []string{"verified"},
			"summary":  "Annotated via MCP",
		},
	})
	if err != nil || annRes.IsError {
		t.Fatalf("MCP annotate_recording failed: err=%v res=%+v", err, annRes)
	}

	// Read-only client must be rejected on all mutating MCP tools.
	roClient := &http.Client{
		Transport: bearerTransport{token: "read-secret", base: http.DefaultTransport},
	}
	c2 := mcp.NewClient(&mcp.Implementation{Name: "ro-client", Version: "1.0"}, nil)
	roSess, err := c2.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		HTTPClient: roClient,
	}, nil)
	if err != nil {
		t.Fatalf("ro mcp Connect: %v", err)
	}
	defer roSess.Close()
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{name: "annotate_recording", args: map[string]any{"id": "rec_01", "summary": "should fail"}},
		{name: "prepare_upload", args: map[string]any{"recording_id": "rec_03"}},
		{name: "commit_recording", args: map[string]any{"id": "rec_03", "files": []map[string]any{{"role": "file", "filename": "data.bin", "sha256": digest, "size_bytes": len(payload)}}}},
	} {
		roMut, callErr := roSess.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      tc.name,
			Arguments: tc.args,
		})
		if callErr == nil && !roMut.IsError {
			t.Fatalf("expected error calling mutating MCP tool %s with read token", tc.name)
		}
	}

	// Verify MCP mutation persisted in store via REST GET.
	resp = doReq(t, http.MethodGet, ts.URL+"/api/v1/recordings/rec_01", "read-secret", nil, nil)
	var got model.Recording
	_ = json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if got.Summary != "Annotated via MCP" || !strings.Contains(strings.Join(got.Tags, ","), "verified") {
		t.Fatalf("MCP annotation did not persist: %+v", got)
	}
}

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}
