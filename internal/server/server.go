package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/NERanger/databay/internal/blob"
	"github.com/NERanger/databay/internal/inspect"
	"github.com/NERanger/databay/internal/store"
	"github.com/NERanger/databay/internal/webui"
	"github.com/tus/tusd/v2/pkg/filelocker"
	"github.com/tus/tusd/v2/pkg/filestore"
	tusd "github.com/tus/tusd/v2/pkg/handler"
)

// Config configures a databay HTTP + tus + MCP Server instance.
type Config struct {
	DataDir   string
	Version   string
	PublicURL string
	Auth      AuthConfig
	Logger    *slog.Logger
}

// Server serves the databay REST API, embedded tusd uploads, and Streamable HTTP MCP.
type Server struct {
	dataDir   string
	version   string
	publicURL string
	auth      AuthConfig
	blobs     *blob.LocalStore
	store     *store.Store
	inspector *inspect.Registry
	handler   http.Handler
	logger    *slog.Logger
}

// New initializes storage, embedded tusd handler, HTTP routes, and MCP server.
func New(cfg Config) (*Server, error) {
	if cfg.DataDir == "" {
		return nil, errors.New("DataDir is required")
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(ioDiscard{}, nil))
	}

	blobs, err := blob.NewLocalStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "databay.db"))
	if err != nil {
		return nil, err
	}

	s := &Server{
		dataDir:   cfg.DataDir,
		version:   cfg.Version,
		publicURL: strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/"),
		auth:      cfg.Auth,
		blobs:     blobs,
		store:     st,
		inspector: inspect.NewDefaultRegistry(),
		logger:    logger,
	}

	tusHandler, err := s.newTusHandler()
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	mux := http.NewServeMux()
	mux.Handle("GET /{$}", webui.IndexHandler())
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", webui.AssetsHandler()))
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	mux.Handle("HEAD /api/v1/blobs/{sha256}", cfg.Auth.requireRole(RoleRead, http.HandlerFunc(s.handleHeadBlob)))
	mux.Handle("GET /api/v1/blobs/{sha256}", cfg.Auth.requireRole(RoleRead, http.HandlerFunc(s.handleGetBlob)))

	tusStripped := http.StripPrefix("/api/v1/tus/", tusHandler)
	tusRoot := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		tusHandler.ServeHTTP(w, r2)
	})
	mux.Handle("/api/v1/tus", cfg.Auth.requireRole(RoleWrite, tusRoot))
	mux.Handle("/api/v1/tus/", cfg.Auth.requireRole(RoleWrite, tusStripped))

	mux.Handle("POST /api/v1/recordings/{id}/commit", cfg.Auth.requireRole(RoleWrite, http.HandlerFunc(s.handleCommitRecording)))
	mux.Handle("GET /api/v1/recordings", cfg.Auth.requireRole(RoleRead, http.HandlerFunc(s.handleListRecordings)))
	mux.Handle("GET /api/v1/recordings/{id}", cfg.Auth.requireRole(RoleRead, http.HandlerFunc(s.handleGetRecording)))
	mux.Handle("PATCH /api/v1/recordings/{id}", cfg.Auth.requireRole(RoleWrite, http.HandlerFunc(s.handleAnnotateRecording)))
	mux.Handle("POST /api/v1/recordings/{id}/events", cfg.Auth.requireRole(RoleWrite, http.HandlerFunc(s.handleAddEvent)))
	mux.Handle("GET /api/v1/recordings/{id}/events", cfg.Auth.requireRole(RoleRead, http.HandlerFunc(s.handleListEvents)))
	mux.Handle("POST /api/v1/recordings/{id}/artifacts", cfg.Auth.requireRole(RoleWrite, http.HandlerFunc(s.handleRegisterArtifact)))

	mux.Handle("GET /api/v1/views", cfg.Auth.requireRole(RoleRead, http.HandlerFunc(s.handleListViews)))
	mux.Handle("PUT /api/v1/views/{name}", cfg.Auth.requireRole(RoleWrite, http.HandlerFunc(s.handleSaveView)))
	mux.Handle("GET /api/v1/stats", cfg.Auth.requireRole(RoleRead, http.HandlerFunc(s.handleStats)))

	mcpHandler := s.newMCPHandler()
	mux.Handle("/mcp", cfg.Auth.requireOrigin(cfg.Auth.requireRole(RoleRead, s.withBaseURL(mcpHandler))))

	s.handler = mux
	return s, nil
}

type baseURLContextKey struct{}

func (s *Server) withBaseURL(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := s.resolveRequestBaseURL(r)
		ctx := context.WithValue(r.Context(), baseURLContextKey{}, base)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) resolveRequestBaseURL(r *http.Request) string {
	if s.publicURL != "" {
		return s.publicURL
	}
	scheme := "http"
	if proto := firstHeaderVal(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		scheme = proto
	} else if r.TLS != nil {
		scheme = "https"
	}
	host := firstHeaderVal(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

func firstHeaderVal(raw string) string {
	if raw == "" {
		return ""
	}
	if idx := strings.IndexByte(raw, ','); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.TrimSpace(raw)
}

func baseURLFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(baseURLContextKey{}).(string); ok {
		return v
	}
	return ""
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Close closes the underlying SQLite database.
func (s *Server) Close() error {
	return s.store.Close()
}

func (s *Server) newTusHandler() (http.Handler, error) {
	uploadDir := filepath.Join(s.dataDir, "staging", "tus")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tus staging dir: %w", err)
	}
	fs := filestore.New(uploadDir)
	fl := filelocker.New(uploadDir)
	composer := tusd.NewStoreComposer()
	fs.UseIn(composer)
	fl.UseIn(composer)

	h, err := tusd.NewHandler(tusd.Config{
		BasePath:                "/api/v1/tus/",
		StoreComposer:           composer,
		DisableDownload:         true,
		RespectForwardedHeaders: true,
		PreFinishResponseCallback: func(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
			binPath := hook.Upload.Storage[filestore.StorageKeyPath]
			infoPath := hook.Upload.Storage[filestore.StorageKeyInfoPath]
			expected := strings.ToLower(strings.TrimSpace(hook.Upload.MetaData["sha256"]))

			digest, _, putErr := s.blobs.PutFromFile(binPath, expected)
			if binPath != "" {
				_ = os.Remove(binPath)
			}
			if infoPath != "" {
				_ = os.Remove(infoPath)
			}
			if putErr != nil {
				status := http.StatusInternalServerError
				if errors.Is(putErr, blob.ErrInvalidDigest) || errors.Is(putErr, blob.ErrDigestMismatch) {
					status = http.StatusBadRequest
				}
				return tusd.HTTPResponse{}, tusd.NewError("ERR_BLOB_PROMOTION", putErr.Error(), status)
			}
			return tusd.HTTPResponse{
				Header: tusd.HTTPHeader{
					"X-Databay-SHA256": digest,
				},
			}, nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("init tusd handler: %w", err)
	}
	return h, nil
}

type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }
