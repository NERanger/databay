package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/NERanger/databay/internal/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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
	Kind        string         `json:"kind" jsonschema:"Event kind (e.g. gnss_outage, loop_closure, failure)"`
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
	}, nil)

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
		Description: "Return complete details for one recording including files, facts, metrics, artifacts, and time-bounded events.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getRecordingInput) (*mcp.CallToolResult, *model.Recording, error) {
		rec, err := s.store.GetRecording(ctx, in.ID)
		if err != nil {
			return nil, nil, err
		}
		return nil, rec, nil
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
		Description: "Attach a point or time-bounded event (e.g. gnss_outage, failure, loop_closure) to a recording (requires write token).",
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
