package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/NERanger/databay/internal/blob"
	"github.com/NERanger/databay/internal/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpInstructions = `databay is a network-accessible content-addressed data vault and recording catalog.
- Search and inspect: use catalog_stats, list_recordings, and get_recording (returns download_urls for every file and artifact).
- Upload large local files: call prepare_upload first with recording_id and file SHA-256 digests/sizes to deduplicate existing blobs and get the exact tus 1.0.0 upload endpoint and headers (or run "databay push <dir>"), upload only missing_files to /api/v1/tus, then call commit_recording.
- Download locally: fetch files from download_urls with Bearer auth, or run "databay pull <id>" to materialize via the read-through SHA-256 cache.
- Never inline large binary files into JSON-RPC tool arguments.`

type listRecordingsInput struct {
	Query           string               `json:"query,omitempty" jsonschema:"Full-text search across id, summary, tags, events, and facts"`
	Tags            []string             `json:"tags,omitempty" jsonschema:"Require all listed tags (AND)"`
	AnyTags         []string             `json:"any_tags,omitempty" jsonschema:"Require at least one listed tag (OR)"`
	Source          string               `json:"source,omitempty" jsonschema:"Filter by source (e.g. benchmark, field, sim)"`
	Device          string               `json:"device,omitempty" jsonschema:"Filter by device identifier"`
	Quality         model.Quality        `json:"quality,omitempty" jsonschema:"Filter by exact quality (gold, usable, noisy, broken)"`
	IncludeBroken   bool                 `json:"include_broken,omitempty" jsonschema:"Include recordings marked broken"`
	HasArtifactKind string               `json:"has_artifact_kind,omitempty" jsonschema:"Require an attached artifact of this kind"`
	HasEventKind    string               `json:"has_event_kind,omitempty" jsonschema:"Require an event of this kind"`
	MinDurationSec  *float64             `json:"min_duration_s,omitempty" jsonschema:"Minimum duration in seconds"`
	MaxDurationSec  *float64             `json:"max_duration_s,omitempty" jsonschema:"Maximum duration in seconds"`
	MetricFilters   []model.MetricFilter `json:"metric_filters,omitempty" jsonschema:"Numeric comparisons against recording metrics"`
	View            string               `json:"view,omitempty" jsonschema:"Apply a named saved view"`
	Limit           int                  `json:"limit,omitempty" jsonschema:"Max recordings to return (default 100, max 500)"`
}

type listRecordingsOutput struct {
	Count      int               `json:"count"`
	Recordings []model.Recording `json:"recordings"`
}

type getRecordingInput struct {
	ID string `json:"id" jsonschema:"Recording ID"`
}

type getRecordingOutput struct {
	Recording            *model.Recording  `json:"recording"`
	DownloadURLs         map[string]string `json:"download_urls"`
	ArtifactDownloadURLs map[string]string `json:"artifact_download_urls,omitempty"`
	PullCommand          string            `json:"pull_command"`
}

type prepareFileInput struct {
	Filename  string `json:"filename" jsonschema:"File name without path separators"`
	SHA256    string `json:"sha256" jsonschema:"Lowercase hex SHA-256 digest of the local file"`
	SizeBytes int64  `json:"size_bytes" jsonschema:"Exact file size in bytes"`
	Role      string `json:"role,omitempty" jsonschema:"Optional role (e.g. file, video, audio, image)"`
}

type prepareUploadInput struct {
	RecordingID string             `json:"recording_id,omitempty" jsonschema:"Target recording ID"`
	Files       []prepareFileInput `json:"files,omitempty" jsonschema:"Local files to check for deduplication and upload"`
}

type prepareSkippedFile struct {
	Filename  string `json:"filename"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	Role      string `json:"role,omitempty"`
}

type prepareMissingFile struct {
	Filename       string            `json:"filename"`
	SHA256         string            `json:"sha256"`
	UploadLength   int64             `json:"upload_length"`
	Role           string            `json:"role,omitempty"`
	UploadMetadata string            `json:"upload_metadata"`
	TusHeaders     map[string]string `json:"tus_headers"`
}

type prepareUploadOutput struct {
	BaseURL        string               `json:"base_url"`
	TusEndpoint    string               `json:"tus_endpoint"`
	CommitEndpoint string               `json:"commit_endpoint"`
	DedupSkipped   []prepareSkippedFile `json:"dedup_skipped"`
	MissingFiles   []prepareMissingFile `json:"missing_files"`
	Steps          []string             `json:"steps"`
	NextMCPTool    string               `json:"next_mcp_tool"`
}

type commitRecordingInput struct {
	ID          string             `json:"id" jsonschema:"Recording ID"`
	Source      string             `json:"source,omitempty" jsonschema:"Source label (e.g. field, benchmark, sim)"`
	Device      string             `json:"device,omitempty" jsonschema:"Device identifier"`
	DurationSec *float64           `json:"duration_s,omitempty" jsonschema:"Optional duration in seconds"`
	CapturedAt  string             `json:"captured_at,omitempty" jsonschema:"Optional RFC3339 capture timestamp"`
	Quality     model.Quality      `json:"quality,omitempty" jsonschema:"Quality: gold, usable, noisy, or broken"`
	Summary     string             `json:"summary,omitempty" jsonschema:"One-line recording summary"`
	Tags        []string           `json:"tags,omitempty" jsonschema:"Initial tags"`
	Facts       map[string]any     `json:"facts,omitempty" jsonschema:"Domain-specific structured facts"`
	Metrics     map[string]float64 `json:"metrics,omitempty" jsonschema:"Initial numeric metrics"`
	Metadata    map[string]any     `json:"metadata,omitempty" jsonschema:"Arbitrary metadata key-value pairs"`
	Files       []model.FileEntry  `json:"files" jsonschema:"Uploaded files belonging to this recording"`
}

type annotateRecordingInput struct {
	ID            string             `json:"id" jsonschema:"Recording ID"`
	Source        *string            `json:"source,omitempty" jsonschema:"Updated source"`
	Device        *string            `json:"device,omitempty" jsonschema:"Updated device"`
	Quality       *model.Quality     `json:"quality,omitempty" jsonschema:"Updated quality: gold, usable, noisy, or broken"`
	Summary       *string            `json:"summary,omitempty" jsonschema:"Updated human/agent summary"`
	AddTags       []string           `json:"add_tags,omitempty" jsonschema:"Tags to add"`
	RemoveTags    []string           `json:"remove_tags,omitempty" jsonschema:"Tags to remove"`
	SetMetrics    map[string]float64 `json:"set_metrics,omitempty" jsonschema:"Numeric metrics to set or overwrite"`
	DeleteMetrics []string           `json:"delete_metrics,omitempty" jsonschema:"Metric keys to remove"`
	MergeMetadata map[string]any     `json:"merge_metadata,omitempty" jsonschema:"Arbitrary metadata keys to merge"`
}

type addEventInput struct {
	RecordingID string         `json:"recording_id" jsonschema:"Recording ID"`
	Kind        string         `json:"kind" jsonschema:"Event kind (e.g. outage, loop_closure, failure)"`
	TStartSec   *float64       `json:"t_start_s,omitempty" jsonschema:"Optional start time in seconds"`
	TEndSec     *float64       `json:"t_end_s,omitempty" jsonschema:"Optional end time in seconds"`
	Summary     string         `json:"summary" jsonschema:"Short description of what happened"`
	Metadata    map[string]any `json:"metadata,omitempty" jsonschema:"Optional structured event payload"`
	Author      string         `json:"author,omitempty" jsonschema:"Author identifier (e.g. agent or user name)"`
}

type manageViewsInput struct {
	Action      string           `json:"action" jsonschema:"Action to run: list or save"`
	Name        string           `json:"name,omitempty" jsonschema:"Saved view name (required for save)"`
	Description string           `json:"description,omitempty" jsonschema:"Saved view description"`
	Filter      model.ListFilter `json:"filter,omitempty" jsonschema:"Filter definition to persist when action=save"`
}

type manageViewsOutput struct {
	Views []model.SavedView `json:"views,omitempty"`
	Saved *model.SavedView  `json:"saved,omitempty"`
}

func requireWriteCtx(ctx context.Context) error {
	if roleFromContext(ctx) < RoleWrite {
		return errors.New("write token required for mutating MCP tool")
	}
	return nil
}

func (s *Server) newMCPHandler() http.Handler {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "databay",
		Version: s.version,
	}, &mcp.ServerOptions{
		Instructions: mcpInstructions,
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_recordings",
		Description: "Search and filter recordings by text, tags, source, device, quality, duration, numeric metrics, events, artifacts, or saved views.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listRecordingsInput) (*mcp.CallToolResult, listRecordingsOutput, error) {
		recs, err := s.store.ListRecordings(ctx, model.ListFilter{
			Query:           in.Query,
			Tags:            in.Tags,
			AnyTags:         in.AnyTags,
			Source:          in.Source,
			Device:          in.Device,
			Quality:         in.Quality,
			IncludeBroken:   in.IncludeBroken,
			HasArtifactKind: in.HasArtifactKind,
			HasEventKind:    in.HasEventKind,
			MinDurationSec:  in.MinDurationSec,
			MaxDurationSec:  in.MaxDurationSec,
			MetricFilters:   in.MetricFilters,
			View:            in.View,
			Limit:           in.Limit,
		})
		if err != nil {
			return nil, listRecordingsOutput{}, err
		}
		if recs == nil {
			recs = []model.Recording{}
		}
		return nil, listRecordingsOutput{Count: len(recs), Recordings: recs}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_recording",
		Description: "Return complete details for one recording including files, download_urls, facts, metrics, artifacts, and time-bounded events.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getRecordingInput) (*mcp.CallToolResult, getRecordingOutput, error) {
		rec, err := s.store.GetRecording(ctx, in.ID)
		if err != nil {
			return nil, getRecordingOutput{}, err
		}
		base := baseURLFromContext(ctx)
		dlURLs := make(map[string]string, len(rec.Files))
		for _, f := range rec.Files {
			dlURLs[f.Filename] = base + "/api/v1/blobs/" + f.SHA256
		}
		var artURLs map[string]string
		if len(rec.Artifacts) > 0 {
			artURLs = make(map[string]string, len(rec.Artifacts))
			for _, a := range rec.Artifacts {
				artURLs[a.Kind+"/"+a.Name] = base + "/api/v1/blobs/" + a.SHA256
			}
		}
		pullCmd := fmt.Sprintf("databay pull %s", rec.ID)
		if base != "" {
			pullCmd = fmt.Sprintf("DATABAY_URL=%s %s", base, pullCmd)
		}
		return nil, getRecordingOutput{
			Recording:            rec,
			DownloadURLs:         dlURLs,
			ArtifactDownloadURLs: artURLs,
			PullCommand:          pullCmd,
		}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "catalog_stats",
		Description: "Summarize recording counts, storage bytes, tag/source/device/quality distributions, and unannotated recording IDs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *model.CatalogStats, error) {
		st, err := s.store.Stats(ctx)
		if err != nil {
			return nil, nil, err
		}
		return nil, st, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "prepare_upload",
		Description: "Check which local files already exist on the server by SHA-256 and return the exact tus 1.0.0 upload endpoint, headers, and commit instructions (requires write token).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in prepareUploadInput) (*mcp.CallToolResult, prepareUploadOutput, error) {
		if err := requireWriteCtx(ctx); err != nil {
			return nil, prepareUploadOutput{}, err
		}
		base := baseURLFromContext(ctx)
		recID := strings.TrimSpace(in.RecordingID)
		commitPath := "/api/v1/recordings/{id}/commit"
		if recID != "" {
			commitPath = "/api/v1/recordings/" + url.PathEscape(recID) + "/commit"
		}

		out := prepareUploadOutput{
			BaseURL:        base,
			TusEndpoint:    base + "/api/v1/tus",
			CommitEndpoint: base + commitPath,
			DedupSkipped:   []prepareSkippedFile{},
			MissingFiles:   []prepareMissingFile{},
			NextMCPTool:    "commit_recording",
		}

		for _, f := range in.Files {
			if f.Filename == "" || strings.ContainsAny(f.Filename, `/\`) {
				return nil, prepareUploadOutput{}, fmt.Errorf("invalid filename %q", f.Filename)
			}
			digest := strings.ToLower(strings.TrimSpace(f.SHA256))
			if err := blob.ValidateDigest(digest); err != nil {
				return nil, prepareUploadOutput{}, fmt.Errorf("file %s: %w", f.Filename, err)
			}
			if f.SizeBytes < 0 {
				return nil, prepareUploadOutput{}, fmt.Errorf("file %s: size_bytes must be >= 0", f.Filename)
			}
			exists, err := s.blobs.Exists(digest)
			if err != nil {
				return nil, prepareUploadOutput{}, err
			}
			if exists {
				out.DedupSkipped = append(out.DedupSkipped, prepareSkippedFile{
					Filename:  f.Filename,
					SHA256:    digest,
					SizeBytes: f.SizeBytes,
					Role:      f.Role,
				})
				continue
			}
			uploadMeta := fmt.Sprintf("filename %s,sha256 %s",
				base64.StdEncoding.EncodeToString([]byte(f.Filename)),
				base64.StdEncoding.EncodeToString([]byte(digest)),
			)
			out.MissingFiles = append(out.MissingFiles, prepareMissingFile{
				Filename:       f.Filename,
				SHA256:         digest,
				UploadLength:   f.SizeBytes,
				Role:           f.Role,
				UploadMetadata: uploadMeta,
				TusHeaders: map[string]string{
					"Authorization":   "Bearer <DATABAY_TOKEN>",
					"Tus-Resumable":   "1.0.0",
					"Upload-Length":   fmt.Sprintf("%d", f.SizeBytes),
					"Upload-Metadata": uploadMeta,
				},
			})
		}

		idHint := recID
		if idHint == "" {
			idHint = "<recording_id>"
		}
		out.Steps = []string{
			fmt.Sprintf("Option A (CLI if available): DATABAY_URL=%s DATABAY_TOKEN=<DATABAY_TOKEN> databay push <local_dir> --id %s", base, idHint),
			fmt.Sprintf("Option B (pure HTTP tus 1.0.0): For each entry in missing_files, POST %s with Tus-Resumable: 1.0.0, Upload-Length, Upload-Metadata, and Bearer token to get a Location URL, then PATCH chunks (Content-Type: application/offset+octet-stream, Upload-Offset) until complete; on interruption query HEAD Location for Upload-Offset.", out.TusEndpoint),
			fmt.Sprintf("Finalize: call MCP tool commit_recording (or POST %s) with recording id and the full files list (both dedup_skipped and newly uploaded).", out.CommitEndpoint),
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "commit_recording",
		Description: "Commit a recording manifest referencing blobs already uploaded via tus or deduplicated (requires write token).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in commitRecordingInput) (*mcp.CallToolResult, *model.Recording, error) {
		if err := requireWriteCtx(ctx); err != nil {
			return nil, nil, err
		}
		rec, _, err := s.commitRecording(ctx, in.ID, model.CommitRequest{
			Source:      in.Source,
			Device:      in.Device,
			DurationSec: in.DurationSec,
			CapturedAt:  in.CapturedAt,
			Quality:     in.Quality,
			Summary:     in.Summary,
			Tags:        in.Tags,
			Facts:       in.Facts,
			Metrics:     in.Metrics,
			Metadata:    in.Metadata,
			Files:       in.Files,
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, rec, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "annotate_recording",
		Description: "Update summary, quality, source, device, tags, metrics, or metadata on a recording (requires write token).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in annotateRecordingInput) (*mcp.CallToolResult, *model.Recording, error) {
		if err := requireWriteCtx(ctx); err != nil {
			return nil, nil, err
		}
		rec, err := s.store.AnnotateRecording(ctx, in.ID, model.AnnotateRequest{
			Source:        in.Source,
			Device:        in.Device,
			Quality:       in.Quality,
			Summary:       in.Summary,
			AddTags:       in.AddTags,
			RemoveTags:    in.RemoveTags,
			SetMetrics:    in.SetMetrics,
			DeleteMetrics: in.DeleteMetrics,
			MergeMetadata: in.MergeMetadata,
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, rec, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "add_event",
		Description: "Attach a point or time-bounded event (e.g. outage, loop_closure, failure) to a recording (requires write token).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in addEventInput) (*mcp.CallToolResult, *model.Event, error) {
		if err := requireWriteCtx(ctx); err != nil {
			return nil, nil, err
		}
		ev, err := s.store.AddEvent(ctx, in.RecordingID, model.AddEventRequest{
			Kind:      in.Kind,
			TStartSec: in.TStartSec,
			TEndSec:   in.TEndSec,
			Summary:   in.Summary,
			Metadata:  in.Metadata,
			Author:    in.Author,
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, ev, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "manage_views",
		Description: "List saved query views or save a new named view (save requires write token).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in manageViewsInput) (*mcp.CallToolResult, manageViewsOutput, error) {
		switch in.Action {
		case "", "list":
			views, err := s.store.ListViews(ctx)
			if err != nil {
				return nil, manageViewsOutput{}, err
			}
			return nil, manageViewsOutput{Views: views}, nil
		case "save":
			if err := requireWriteCtx(ctx); err != nil {
				return nil, manageViewsOutput{}, err
			}
			saved, err := s.store.SaveView(ctx, model.SavedView{
				Name:        in.Name,
				Description: in.Description,
				Filter:      in.Filter,
			})
			if err != nil {
				return nil, manageViewsOutput{}, err
			}
			return nil, manageViewsOutput{Saved: saved}, nil
		default:
			return nil, manageViewsOutput{}, errors.New("action must be 'list' or 'save'")
		}
	})

	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		DisableLocalhostProtection: true,
	})
}
