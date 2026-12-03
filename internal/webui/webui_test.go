package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIndexAndAssetsHandlers(t *testing.T) {
	indexH := IndexHandler()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	indexH.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("index status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("index Content-Type = %q, want text/html", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options: nosniff")
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("unexpected Content-Security-Policy: %q", csp)
	}
	body := rec.Body.String()
	for _, needle := range []string{`/assets/styles.css`, `/assets/app.js`, `id="search-input"`, `id="inspector"`} {
		if !strings.Contains(body, needle) {
			t.Fatalf("index HTML missing %q", needle)
		}
	}

	assetsH := http.StripPrefix("/assets/", AssetsHandler())
	for _, tc := range []struct {
		path   string
		wantCT string
	}{
		{"/assets/styles.css", "text/css"},
		{"/assets/app.js", "javascript"},
		{"/assets/api.js", "javascript"},
		{"/assets/state.js", "javascript"},
		{"/assets/ui.js", "javascript"},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		w := httptest.NewRecorder()
		assetsH.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", tc.path, w.Code)
		}
		if ct := strings.ToLower(w.Header().Get("Content-Type")); !strings.Contains(ct, tc.wantCT) {
			t.Fatalf("GET %s Content-Type = %q, want substring %q", tc.path, ct, tc.wantCT)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("GET %s missing X-Content-Type-Options: nosniff", tc.path)
		}
	}

	missingReq := httptest.NewRequest(http.MethodGet, "/assets/does-not-exist.js", nil)
	missingRec := httptest.NewRecorder()
	assetsH.ServeHTTP(missingRec, missingReq)
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", missingRec.Code)
	}
}
