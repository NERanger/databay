package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/NERanger/databay/internal/inspect"
	"github.com/NERanger/databay/internal/model"
)

func floatPtr(v float64) *float64 { return &v }
func strPtr(v string) *string     { return &v }

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "databay.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestCommitAnnotateEventsArtifactsViewsAndQueries(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	dur1 := 112.5
	_, err := st.CommitRecording(ctx, "kitti_seq06", model.CommitRequest{
		Source:  "benchmark",
		Device:  "kitti_car",
		Quality: model.QualityGold,
		Summary: "Urban loop closure with clean RTK",
		Tags:    []string{"driving", "loop_closure"},
		Metrics: map[string]float64{"gnss_max_gap_s": 0.5},
		Files: []model.FileEntry{
			{Role: "file", Filename: "sensor.bin", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SizeBytes: 1000},
			{Role: "video", Filename: "video.mp4", SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", SizeBytes: 2000},
		},
	}, inspect.BundleOutput{
		InspectorVersion: "v1",
		DurationSec:      &dur1,
		Facts:            map[string]any{"file_count": 2},
		Metrics:          map[string]float64{"duration_s": dur1},
	})
	if err != nil {
		t.Fatalf("CommitRecording kitti_seq06: %v", err)
	}

	dur2 := 95.0
	_, err = st.CommitRecording(ctx, "xiaomi_field_01", model.CommitRequest{
		Source:      "field",
		Device:      "xiaomi14",
		DurationSec: &dur2,
		Quality:     model.QualityUsable,
		Summary:     "Hand-held garage entry with 22s GNSS outage",
		Tags:        []string{"handheld", "gnss_outage"},
		Facts:       map[string]any{"sensor_rig": "ultrawide_imu_v2"},
		Metrics:     map[string]float64{"gnss_max_gap_s": 22.4},
		Files: []model.FileEntry{
			{Role: "file", Filename: "sensors.bin", SHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", SizeBytes: 1500},
		},
	}, inspect.BundleOutput{
		InspectorVersion: "v1",
		Facts:            map[string]any{"file_count": 1},
		Metrics:          map[string]float64{"file_count": 1},
	})
	if err != nil {
		t.Fatalf("CommitRecording xiaomi_field_01: %v", err)
	}

	_, err = st.CommitRecording(ctx, "broken_01", model.CommitRequest{
		Source:  "field",
		Device:  "xiaomi14",
		Quality: model.QualityBroken,
		Files: []model.FileEntry{
			{Role: "file", Filename: "sensors.bin", SHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", SizeBytes: 100},
		},
	}, inspect.BundleOutput{InspectorVersion: "v1"})
	if err != nil {
		t.Fatalf("CommitRecording broken_01: %v", err)
	}

	// Default ListRecordings excludes QualityBroken.
	recs, err := st.ListRecordings(ctx, model.ListFilter{})
	if err != nil || len(recs) != 2 {
		t.Fatalf("expected 2 non-broken recordings, got %d (err=%v)", len(recs), err)
	}

	// IncludeBroken brings back broken_01.
	recs, err = st.ListRecordings(ctx, model.ListFilter{IncludeBroken: true})
	if err != nil || len(recs) != 3 {
		t.Fatalf("expected 3 recordings with IncludeBroken, got %d (err=%v)", len(recs), err)
	}

	// FTS5 query with hyphenated/non-trivial token safety and client-supplied facts.
	recs, err = st.ListRecordings(ctx, model.ListFilter{Query: "Hand-held garage"})
	if err != nil || len(recs) != 1 || recs[0].ID != "xiaomi_field_01" {
		t.Fatalf("FTS5 query failed: got %+v err=%v", recs, err)
	}
	recs, err = st.ListRecordings(ctx, model.ListFilter{Query: "ultrawide_imu_v2"})
	if err != nil || len(recs) != 1 || recs[0].ID != "xiaomi_field_01" || recs[0].DurationSec == nil || *recs[0].DurationSec != 95.0 {
		t.Fatalf("FTS5 query on client facts/duration failed: got %+v err=%v", recs, err)
	}

	// Metric range filter.
	recs, err = st.ListRecordings(ctx, model.ListFilter{
		MetricFilters: []model.MetricFilter{{Key: "gnss_max_gap_s", Op: ">=", Value: 10}},
	})
	if err != nil || len(recs) != 1 || recs[0].ID != "xiaomi_field_01" {
		t.Fatalf("MetricFilters failed: got %+v err=%v", recs, err)
	}

	// Add event & artifact.
	ev, err := st.AddEvent(ctx, "xiaomi_field_01", model.AddEventRequest{
		Kind:      "gnss_outage",
		TStartSec: floatPtr(40.0),
		TEndSec:   floatPtr(62.4),
		Summary:   "Entered concrete ramp",
		Author:    "agent",
	})
	if err != nil || ev.ID == 0 {
		t.Fatalf("AddEvent: %v", err)
	}
	art, err := st.UpsertArtifact(ctx, "xiaomi_field_01", model.RegisterArtifactRequest{
		Kind:      "pseudo_gt",
		Name:      "vi_gnss_gtsam_v4.tum",
		SHA256:    "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		SizeBytes: 512,
	})
	if err != nil || art.ID == 0 {
		t.Fatalf("UpsertArtifact: %v", err)
	}

	// Filter by event kind & artifact kind.
	recs, err = st.ListRecordings(ctx, model.ListFilter{HasEventKind: "gnss_outage", HasArtifactKind: "pseudo_gt"})
	if err != nil || len(recs) != 1 || recs[0].ID != "xiaomi_field_01" {
		t.Fatalf("HasEventKind/HasArtifactKind failed: %+v err=%v", recs, err)
	}

	// Save view and query through view.
	_, err = st.SaveView(ctx, model.SavedView{
		Name:        "hard_gnss",
		Description: "Field runs with >=10s GNSS outage",
		Filter: model.ListFilter{
			Source:        "field",
			MetricFilters: []model.MetricFilter{{Key: "gnss_max_gap_s", Op: ">=", Value: 10}},
		},
	})
	if err != nil {
		t.Fatalf("SaveView: %v", err)
	}
	recs, err = st.ListRecordings(ctx, model.ListFilter{View: "hard_gnss"})
	if err != nil || len(recs) != 1 || recs[0].ID != "xiaomi_field_01" {
		t.Fatalf("ListRecordings via view failed: %+v err=%v", recs, err)
	}

	// Annotate recording & check idempotent re-commit preserves annotations/tags/events.
	_, err = st.AnnotateRecording(ctx, "xiaomi_field_01", model.AnnotateRequest{
		Summary: strPtr("Garage entry updated"),
		AddTags: []string{"underground"},
	})
	if err != nil {
		t.Fatalf("AnnotateRecording: %v", err)
	}
	recommitted, err := st.CommitRecording(ctx, "xiaomi_field_01", model.CommitRequest{
		Files: []model.FileEntry{
			{Role: "file", Filename: "sensors.bin", SHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", SizeBytes: 1500},
		},
	}, inspect.BundleOutput{InspectorVersion: "v2", Facts: map[string]any{"file_count": 1}})
	if err != nil {
		t.Fatalf("re-commit: %v", err)
	}
	if recommitted.Summary != "Garage entry updated" || len(recommitted.Tags) != 3 || len(recommitted.Events) != 1 || len(recommitted.Artifacts) != 1 {
		t.Fatalf("idempotent re-commit lost annotations/events/artifacts: %+v", recommitted)
	}

	// Stats check.
	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.TotalRecordings != 3 || stats.UniqueBlobs != 5 || stats.TotalBytes != 5112 || stats.TotalEvents != 1 || stats.TotalArtifacts != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if len(stats.UnannotatedIDs) != 1 || stats.UnannotatedIDs[0] != "broken_01" {
		t.Fatalf("unexpected UnannotatedIDs: %+v", stats.UnannotatedIDs)
	}
}
