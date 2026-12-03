package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/NERanger/databay/internal/inspect"
	"github.com/NERanger/databay/internal/model"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid argument")
)

// Store wraps SQLite persistence for databay recordings, artifacts, events, and views.
type Store struct {
	db *sql.DB
}

// Open opens or initializes the SQLite database at dbPath with WAL and FTS5 enabled.
func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply pragma %q: %w", p, err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS recordings (
			id TEXT PRIMARY KEY,
			fingerprint TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT '',
			device TEXT NOT NULL DEFAULT '',
			duration_s REAL,
			captured_at TEXT NOT NULL DEFAULT '',
			quality TEXT NOT NULL DEFAULT 'usable',
			summary TEXT NOT NULL DEFAULT '',
			inspector_version TEXT NOT NULL DEFAULT '',
			facts_json TEXT NOT NULL DEFAULT '{}',
			metadata_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_recordings_source ON recordings(source);`,
		`CREATE INDEX IF NOT EXISTS idx_recordings_device ON recordings(device);`,
		`CREATE INDEX IF NOT EXISTS idx_recordings_quality ON recordings(quality);`,
		`CREATE TABLE IF NOT EXISTS recording_files (
			recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
			role TEXT NOT NULL,
			filename TEXT NOT NULL,
			sha256 TEXT NOT NULL,
			size_bytes INTEGER NOT NULL,
			content_type TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (recording_id, filename)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_recording_files_sha256 ON recording_files(sha256);`,
		`CREATE TABLE IF NOT EXISTS recording_artifacts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			name TEXT NOT NULL,
			sha256 TEXT NOT NULL,
			size_bytes INTEGER NOT NULL,
			metadata_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL,
			UNIQUE(recording_id, kind, name)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_recording_artifacts_kind ON recording_artifacts(kind);`,
		`CREATE TABLE IF NOT EXISTS recording_tags (
			recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
			tag TEXT NOT NULL,
			PRIMARY KEY (recording_id, tag)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_recording_tags_tag ON recording_tags(tag);`,
		`CREATE TABLE IF NOT EXISTS recording_metrics (
			recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
			key TEXT NOT NULL,
			value REAL NOT NULL,
			PRIMARY KEY (recording_id, key)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_recording_metrics_kv ON recording_metrics(key, value);`,
		`CREATE TABLE IF NOT EXISTS recording_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			t_start_s REAL,
			t_end_s REAL,
			summary TEXT NOT NULL DEFAULT '',
			metadata_json TEXT NOT NULL DEFAULT '{}',
			author TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_recording_events_rec_kind ON recording_events(recording_id, kind);`,
		`CREATE TABLE IF NOT EXISTS saved_views (
			name TEXT PRIMARY KEY,
			description TEXT NOT NULL DEFAULT '',
			filter_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS recordings_fts USING fts5(recording_id UNINDEXED, text);`,
	}

	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate sqlite: %w", err)
		}
	}
	return nil
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func computeFingerprint(files []model.FileEntry) string {
	sorted := make([]model.FileEntry, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Filename < sorted[j].Filename
	})
	h := sha256.New()
	for _, f := range sorted {
		_, _ = fmt.Fprintf(h, "%s:%s:%d\n", f.Filename, f.SHA256, f.SizeBytes)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func marshalJSONMap(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalJSONMap(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}
	}
	out := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func normalizeTag(t string) string {
	return strings.TrimSpace(t)
}

func validateRecordingID(id string) error {
	if id == "" || len(id) > 128 {
		return fmt.Errorf("%w: recording id must be 1..128 chars", ErrInvalid)
	}
	if strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return fmt.Errorf("%w: invalid recording id %q", ErrInvalid, id)
	}
	return nil
}

// CommitRecording idempotently upserts a recording, refreshing immutable facts and files
// while preserving existing annotations, tags, metrics, artifacts, and events.
func (s *Store) CommitRecording(ctx context.Context, id string, req model.CommitRequest, inspected inspect.BundleOutput) (*model.Recording, error) {
	if err := validateRecordingID(id); err != nil {
		return nil, err
	}
	if len(req.Files) == 0 {
		return nil, fmt.Errorf("%w: at least one file is required", ErrInvalid)
	}
	if req.Quality != "" && !model.ValidQuality(req.Quality) {
		return nil, fmt.Errorf("%w: invalid quality %q", ErrInvalid, req.Quality)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	now := nowUTC()
	fp := computeFingerprint(req.Files)
	mergedFacts := make(map[string]any, len(inspected.Facts)+len(req.Facts))
	for k, v := range inspected.Facts {
		mergedFacts[k] = v
	}
	for k, v := range req.Facts {
		if v == nil {
			delete(mergedFacts, k)
		} else {
			mergedFacts[k] = v
		}
	}
	factsJSON, err := marshalJSONMap(mergedFacts)
	if err != nil {
		return nil, err
	}

	var exists bool
	var curSource, curDevice, curCapturedAt, curQuality, curSummary, curMetaJSON, curCreatedAt string
	var curDuration sql.NullFloat64
	err = tx.QueryRowContext(ctx, `
		SELECT source, device, duration_s, captured_at, quality, summary, metadata_json, created_at
		FROM recordings WHERE id = ?`, id,
	).Scan(&curSource, &curDevice, &curDuration, &curCapturedAt, &curQuality, &curSummary, &curMetaJSON, &curCreatedAt)
	if err == nil {
		exists = true
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	source := curSource
	if req.Source != "" {
		source = req.Source
	}
	device := curDevice
	if req.Device != "" {
		device = req.Device
	}
	capturedAt := curCapturedAt
	if req.CapturedAt != "" {
		capturedAt = req.CapturedAt
	} else if capturedAt == "" && inspected.CapturedAt != "" {
		capturedAt = inspected.CapturedAt
	}
	quality := model.Quality(curQuality)
	if quality == "" {
		quality = model.QualityUsable
	}
	if req.Quality != "" {
		quality = req.Quality
	}
	summary := curSummary
	if req.Summary != "" {
		summary = req.Summary
	}

	var durationVal any
	if req.DurationSec != nil {
		durationVal = *req.DurationSec
	} else if inspected.DurationSec != nil {
		durationVal = *inspected.DurationSec
	} else if curDuration.Valid {
		durationVal = curDuration.Float64
	}

	mergedMeta := unmarshalJSONMap(curMetaJSON)
	for k, v := range req.Metadata {
		if v == nil {
			delete(mergedMeta, k)
		} else {
			mergedMeta[k] = v
		}
	}
	metaJSON, err := marshalJSONMap(mergedMeta)
	if err != nil {
		return nil, err
	}

	if !exists {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO recordings (
				id, fingerprint, source, device, duration_s, captured_at, quality,
				summary, inspector_version, facts_json, metadata_json, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, fp, source, device, durationVal, capturedAt, string(quality),
			summary, inspected.InspectorVersion, factsJSON, metaJSON, now, now,
		)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE recordings
			SET fingerprint = ?, source = ?, device = ?, duration_s = ?, captured_at = ?,
				quality = ?, summary = ?, inspector_version = ?, facts_json = ?,
				metadata_json = ?, updated_at = ?
			WHERE id = ?`,
			fp, source, device, durationVal, capturedAt, string(quality),
			summary, inspected.InspectorVersion, factsJSON, metaJSON, now, id,
		)
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM recording_files WHERE recording_id = ?`, id); err != nil {
		return nil, err
	}
	for _, f := range req.Files {
		role := f.Role
		if role == "" {
			role = "data"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO recording_files (recording_id, role, filename, sha256, size_bytes, content_type)
			VALUES (?, ?, ?, ?, ?, ?)`,
			id, role, f.Filename, f.SHA256, f.SizeBytes, f.ContentType,
		); err != nil {
			return nil, err
		}
	}

	for _, t := range req.Tags {
		tag := normalizeTag(t)
		if tag == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO recording_tags (recording_id, tag) VALUES (?, ?)`, id, tag,
		); err != nil {
			return nil, err
		}
	}

	for k, v := range inspected.Metrics {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO recording_metrics (recording_id, key, value) VALUES (?, ?, ?)
			ON CONFLICT(recording_id, key) DO UPDATE SET value = excluded.value`, id, k, v,
		); err != nil {
			return nil, err
		}
	}
	for k, v := range req.Metrics {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO recording_metrics (recording_id, key, value) VALUES (?, ?, ?)
			ON CONFLICT(recording_id, key) DO UPDATE SET value = excluded.value`, id, k, v,
		); err != nil {
			return nil, err
		}
	}

	if err := s.rebuildFTS(ctx, tx, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRecording(ctx, id)
}

// AnnotateRecording updates human/agent annotations, tags, metrics, and metadata.
func (s *Store) AnnotateRecording(ctx context.Context, id string, req model.AnnotateRequest) (*model.Recording, error) {
	if req.Quality != nil && !model.ValidQuality(*req.Quality) {
		return nil, fmt.Errorf("%w: invalid quality %q", ErrInvalid, *req.Quality)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var source, device, quality, summary, metaJSON string
	err = tx.QueryRowContext(ctx, `
		SELECT source, device, quality, summary, metadata_json FROM recordings WHERE id = ?`, id,
	).Scan(&source, &device, &quality, &summary, &metaJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if req.Source != nil {
		source = *req.Source
	}
	if req.Device != nil {
		device = *req.Device
	}
	if req.Quality != nil {
		quality = string(*req.Quality)
	}
	if req.Summary != nil {
		summary = *req.Summary
	}

	mergedMeta := unmarshalJSONMap(metaJSON)
	for k, v := range req.MergeMetadata {
		if v == nil {
			delete(mergedMeta, k)
		} else {
			mergedMeta[k] = v
		}
	}
	newMetaJSON, err := marshalJSONMap(mergedMeta)
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE recordings SET source = ?, device = ?, quality = ?, summary = ?, metadata_json = ?, updated_at = ?
		WHERE id = ?`,
		source, device, quality, summary, newMetaJSON, nowUTC(), id,
	); err != nil {
		return nil, err
	}

	for _, t := range req.AddTags {
		tag := normalizeTag(t)
		if tag == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO recording_tags (recording_id, tag) VALUES (?, ?)`, id, tag,
		); err != nil {
			return nil, err
		}
	}
	for _, t := range req.RemoveTags {
		tag := normalizeTag(t)
		if tag == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM recording_tags WHERE recording_id = ? AND tag = ?`, id, tag,
		); err != nil {
			return nil, err
		}
	}

	for k, v := range req.SetMetrics {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO recording_metrics (recording_id, key, value) VALUES (?, ?, ?)
			ON CONFLICT(recording_id, key) DO UPDATE SET value = excluded.value`, id, k, v,
		); err != nil {
			return nil, err
		}
	}
	for _, k := range req.DeleteMetrics {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM recording_metrics WHERE recording_id = ? AND key = ?`, id, k,
		); err != nil {
			return nil, err
		}
	}

	if err := s.rebuildFTS(ctx, tx, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRecording(ctx, id)
}

// AddEvent appends a point or time-bounded event to a recording.
func (s *Store) AddEvent(ctx context.Context, recordingID string, req model.AddEventRequest) (*model.Event, error) {
	if strings.TrimSpace(req.Kind) == "" {
		return nil, fmt.Errorf("%w: event kind is required", ErrInvalid)
	}
	if req.TStartSec != nil && req.TEndSec != nil && *req.TEndSec < *req.TStartSec {
		return nil, fmt.Errorf("%w: t_end_s must be >= t_start_s", ErrInvalid)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM recordings WHERE id = ?`, recordingID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	metaJSON, err := marshalJSONMap(req.Metadata)
	if err != nil {
		return nil, err
	}
	now := nowUTC()
	var tStart, tEnd any
	if req.TStartSec != nil {
		tStart = *req.TStartSec
	}
	if req.TEndSec != nil {
		tEnd = *req.TEndSec
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO recording_events (recording_id, kind, t_start_s, t_end_s, summary, metadata_json, author, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		recordingID, strings.TrimSpace(req.Kind), tStart, tEnd, req.Summary, metaJSON, req.Author, now,
	)
	if err != nil {
		return nil, err
	}
	eventID, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := s.rebuildFTS(ctx, tx, recordingID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &model.Event{
		ID:        eventID,
		Recording: recordingID,
		Kind:      strings.TrimSpace(req.Kind),
		TStartSec: req.TStartSec,
		TEndSec:   req.TEndSec,
		Summary:   req.Summary,
		Metadata:  req.Metadata,
		Author:    req.Author,
		CreatedAt: now,
	}, nil
}

// ListEvents lists all events for a recording ordered by start time then id.
func (s *Store) ListEvents(ctx context.Context, recordingID string) ([]model.Event, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM recordings WHERE id = ?`, recordingID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return s.loadEvents(ctx, recordingID)
}

// UpsertArtifact attaches or updates a derived artifact on a recording.
func (s *Store) UpsertArtifact(ctx context.Context, recordingID string, req model.RegisterArtifactRequest) (*model.Artifact, error) {
	if strings.TrimSpace(req.Kind) == "" || strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("%w: artifact kind and name are required", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM recordings WHERE id = ?`, recordingID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	metaJSON, err := marshalJSONMap(req.Metadata)
	if err != nil {
		return nil, err
	}
	now := nowUTC()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO recording_artifacts (recording_id, kind, name, sha256, size_bytes, metadata_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(recording_id, kind, name) DO UPDATE SET
			sha256 = excluded.sha256,
			size_bytes = excluded.size_bytes,
			metadata_json = excluded.metadata_json,
			created_at = excluded.created_at`,
		recordingID, strings.TrimSpace(req.Kind), strings.TrimSpace(req.Name), req.SHA256, req.SizeBytes, metaJSON, now,
	); err != nil {
		return nil, err
	}

	var art model.Artifact
	var rawMeta string
	if err := tx.QueryRowContext(ctx, `
		SELECT id, recording_id, kind, name, sha256, size_bytes, metadata_json, created_at
		FROM recording_artifacts WHERE recording_id = ? AND kind = ? AND name = ?`,
		recordingID, strings.TrimSpace(req.Kind), strings.TrimSpace(req.Name),
	).Scan(&art.ID, &art.Recording, &art.Kind, &art.Name, &art.SHA256, &art.SizeBytes, &rawMeta, &art.CreatedAt); err != nil {
		return nil, err
	}
	art.Metadata = unmarshalJSONMap(rawMeta)

	if err := s.rebuildFTS(ctx, tx, recordingID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &art, nil
}

// GetRecording returns a full recording including files, tags, metrics, artifacts, and events.
func (s *Store) GetRecording(ctx context.Context, id string) (*model.Recording, error) {
	var rec model.Recording
	var dur sql.NullFloat64
	var qual, factsRaw, metaRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, fingerprint, source, device, duration_s, captured_at, quality, summary,
			inspector_version, facts_json, metadata_json, created_at, updated_at
		FROM recordings WHERE id = ?`, id,
	).Scan(
		&rec.ID, &rec.Fingerprint, &rec.Source, &rec.Device, &dur, &rec.CapturedAt, &qual, &rec.Summary,
		&rec.InspectorVersion, &factsRaw, &metaRaw, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if dur.Valid {
		d := dur.Float64
		rec.DurationSec = &d
	}
	rec.Quality = model.Quality(qual)
	rec.Facts = unmarshalJSONMap(factsRaw)
	rec.Metadata = unmarshalJSONMap(metaRaw)

	if err := s.hydrateRecording(ctx, &rec, true); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *Store) hydrateRecording(ctx context.Context, rec *model.Recording, includeDetails bool) error {
	tagRows, err := s.db.QueryContext(ctx, `SELECT tag FROM recording_tags WHERE recording_id = ? ORDER BY tag`, rec.ID)
	if err != nil {
		return err
	}
	defer tagRows.Close()
	for tagRows.Next() {
		var t string
		if err := tagRows.Scan(&t); err != nil {
			return err
		}
		rec.Tags = append(rec.Tags, t)
	}
	if err := tagRows.Err(); err != nil {
		return err
	}

	metricRows, err := s.db.QueryContext(ctx, `SELECT key, value FROM recording_metrics WHERE recording_id = ? ORDER BY key`, rec.ID)
	if err != nil {
		return err
	}
	defer metricRows.Close()
	rec.Metrics = map[string]float64{}
	for metricRows.Next() {
		var k string
		var v float64
		if err := metricRows.Scan(&k, &v); err != nil {
			return err
		}
		rec.Metrics[k] = v
	}
	if err := metricRows.Err(); err != nil {
		return err
	}

	fileRows, err := s.db.QueryContext(ctx, `
		SELECT role, filename, sha256, size_bytes, content_type
		FROM recording_files WHERE recording_id = ? ORDER BY filename`, rec.ID)
	if err != nil {
		return err
	}
	defer fileRows.Close()
	for fileRows.Next() {
		var fe model.FileEntry
		if err := fileRows.Scan(&fe.Role, &fe.Filename, &fe.SHA256, &fe.SizeBytes, &fe.ContentType); err != nil {
			return err
		}
		rec.Files = append(rec.Files, fe)
	}
	if err := fileRows.Err(); err != nil {
		return err
	}

	if !includeDetails {
		return nil
	}

	artRows, err := s.db.QueryContext(ctx, `
		SELECT id, recording_id, kind, name, sha256, size_bytes, metadata_json, created_at
		FROM recording_artifacts WHERE recording_id = ? ORDER BY kind, name`, rec.ID)
	if err != nil {
		return err
	}
	defer artRows.Close()
	for artRows.Next() {
		var a model.Artifact
		var rawMeta string
		if err := artRows.Scan(&a.ID, &a.Recording, &a.Kind, &a.Name, &a.SHA256, &a.SizeBytes, &rawMeta, &a.CreatedAt); err != nil {
			return err
		}
		a.Metadata = unmarshalJSONMap(rawMeta)
		rec.Artifacts = append(rec.Artifacts, a)
	}
	if err := artRows.Err(); err != nil {
		return err
	}

	ev, err := s.loadEvents(ctx, rec.ID)
	if err != nil {
		return err
	}
	rec.Events = ev
	return nil
}

func (s *Store) loadEvents(ctx context.Context, recordingID string) ([]model.Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, recording_id, kind, t_start_s, t_end_s, summary, metadata_json, author, created_at
		FROM recording_events WHERE recording_id = ? ORDER BY COALESCE(t_start_s, -1), id`, recordingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []model.Event
	for rows.Next() {
		var e model.Event
		var tStart, tEnd sql.NullFloat64
		var rawMeta string
		if err := rows.Scan(&e.ID, &e.Recording, &e.Kind, &tStart, &tEnd, &e.Summary, &rawMeta, &e.Author, &e.CreatedAt); err != nil {
			return nil, err
		}
		if tStart.Valid {
			v := tStart.Float64
			e.TStartSec = &v
		}
		if tEnd.Valid {
			v := tEnd.Float64
			e.TEndSec = &v
		}
		e.Metadata = unmarshalJSONMap(rawMeta)
		events = append(events, e)
	}
	return events, rows.Err()
}

// ListRecordings queries recordings matching all specified filters.
func (s *Store) ListRecordings(ctx context.Context, filter model.ListFilter) ([]model.Recording, error) {
	if filter.View != "" {
		v, err := s.GetView(ctx, filter.View)
		if err != nil {
			return nil, err
		}
		filter = mergeFilterWithView(v.Filter, filter)
	}

	var where []string
	var args []any

	if filter.Query != "" {
		ftsQuery := sanitizeFTSQuery(filter.Query)
		if ftsQuery != "" {
			where = append(where, `r.id IN (SELECT recording_id FROM recordings_fts WHERE recordings_fts MATCH ?)`)
			args = append(args, ftsQuery)
		}
	}
	if filter.Source != "" {
		where = append(where, `r.source = ?`)
		args = append(args, filter.Source)
	}
	if filter.Device != "" {
		where = append(where, `r.device = ?`)
		args = append(args, filter.Device)
	}
	if filter.Quality != "" {
		where = append(where, `r.quality = ?`)
		args = append(args, string(filter.Quality))
	} else if !filter.IncludeBroken {
		where = append(where, `r.quality != 'broken'`)
	}
	if filter.MinDurationSec != nil {
		where = append(where, `r.duration_s IS NOT NULL AND r.duration_s >= ?`)
		args = append(args, *filter.MinDurationSec)
	}
	if filter.MaxDurationSec != nil {
		where = append(where, `r.duration_s IS NOT NULL AND r.duration_s <= ?`)
		args = append(args, *filter.MaxDurationSec)
	}
	if filter.HasArtifactKind != "" {
		where = append(where, `EXISTS (SELECT 1 FROM recording_artifacts a WHERE a.recording_id = r.id AND a.kind = ?)`)
		args = append(args, filter.HasArtifactKind)
	}
	if filter.HasEventKind != "" {
		where = append(where, `EXISTS (SELECT 1 FROM recording_events e WHERE e.recording_id = r.id AND e.kind = ?)`)
		args = append(args, filter.HasEventKind)
	}
	for _, t := range filter.Tags {
		tag := normalizeTag(t)
		if tag == "" {
			continue
		}
		where = append(where, `EXISTS (SELECT 1 FROM recording_tags rt WHERE rt.recording_id = r.id AND rt.tag = ?)`)
		args = append(args, tag)
	}
	if len(filter.AnyTags) > 0 {
		var ph []string
		for _, t := range filter.AnyTags {
			tag := normalizeTag(t)
			if tag == "" {
				continue
			}
			ph = append(ph, "?")
			args = append(args, tag)
		}
		if len(ph) > 0 {
			where = append(where, fmt.Sprintf(`EXISTS (SELECT 1 FROM recording_tags rt WHERE rt.recording_id = r.id AND rt.tag IN (%s))`, strings.Join(ph, ",")))
		}
	}
	for _, mf := range filter.MetricFilters {
		if !model.ValidMetricOp(mf.Op) || strings.TrimSpace(mf.Key) == "" {
			return nil, fmt.Errorf("%w: invalid metric filter (%q %q)", ErrInvalid, mf.Key, mf.Op)
		}
		where = append(where, fmt.Sprintf(`EXISTS (SELECT 1 FROM recording_metrics rm WHERE rm.recording_id = r.id AND rm.key = ? AND rm.value %s ?)`, mf.Op))
		args = append(args, mf.Key, mf.Value)
	}

	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	query := `SELECT r.id, r.fingerprint, r.source, r.device, r.duration_s, r.captured_at, r.quality, r.summary,
		r.inspector_version, r.facts_json, r.metadata_json, r.created_at, r.updated_at FROM recordings r`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, ` AND `)
	}
	query += ` ORDER BY r.updated_at DESC, r.id ASC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var recs []model.Recording
	for rows.Next() {
		var rec model.Recording
		var dur sql.NullFloat64
		var qual, factsRaw, metaRaw string
		if err := rows.Scan(
			&rec.ID, &rec.Fingerprint, &rec.Source, &rec.Device, &dur, &rec.CapturedAt, &qual, &rec.Summary,
			&rec.InspectorVersion, &factsRaw, &metaRaw, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if dur.Valid {
			d := dur.Float64
			rec.DurationSec = &d
		}
		rec.Quality = model.Quality(qual)
		rec.Facts = unmarshalJSONMap(factsRaw)
		rec.Metadata = unmarshalJSONMap(metaRaw)
		recs = append(recs, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range recs {
		if err := s.hydrateRecording(ctx, &recs[i], false); err != nil {
			return nil, err
		}
	}
	return recs, nil
}

func mergeFilterWithView(base, override model.ListFilter) model.ListFilter {
	out := base
	if override.Query != "" {
		out.Query = override.Query
	}
	if len(override.Tags) > 0 {
		out.Tags = append(out.Tags, override.Tags...)
	}
	if len(override.AnyTags) > 0 {
		out.AnyTags = override.AnyTags
	}
	if override.Source != "" {
		out.Source = override.Source
	}
	if override.Device != "" {
		out.Device = override.Device
	}
	if override.Quality != "" {
		out.Quality = override.Quality
	}
	if override.IncludeBroken {
		out.IncludeBroken = true
	}
	if override.HasArtifactKind != "" {
		out.HasArtifactKind = override.HasArtifactKind
	}
	if override.HasEventKind != "" {
		out.HasEventKind = override.HasEventKind
	}
	if override.MinDurationSec != nil {
		out.MinDurationSec = override.MinDurationSec
	}
	if override.MaxDurationSec != nil {
		out.MaxDurationSec = override.MaxDurationSec
	}
	if len(override.MetricFilters) > 0 {
		out.MetricFilters = append(out.MetricFilters, override.MetricFilters...)
	}
	if override.Limit > 0 {
		out.Limit = override.Limit
	}
	if override.Offset > 0 {
		out.Offset = override.Offset
	}
	return out
}

func sanitizeFTSQuery(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		clean := strings.ReplaceAll(f, `"`, `""`)
		parts = append(parts, `"`+clean+`"`)
	}
	return strings.Join(parts, " ")
}

// SaveView creates or updates a named saved view.
func (s *Store) SaveView(ctx context.Context, view model.SavedView) (*model.SavedView, error) {
	name := strings.TrimSpace(view.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: view name is required", ErrInvalid)
	}
	view.Filter.View = ""
	rawFilter, err := json.Marshal(view.Filter)
	if err != nil {
		return nil, err
	}
	now := nowUTC()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO saved_views (name, description, filter_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
			description = excluded.description,
			filter_json = excluded.filter_json,
			updated_at = excluded.updated_at`,
		name, view.Description, string(rawFilter), now, now,
	); err != nil {
		return nil, err
	}
	return s.GetView(ctx, name)
}

// GetView retrieves a saved view by name.
func (s *Store) GetView(ctx context.Context, name string) (*model.SavedView, error) {
	var v model.SavedView
	var rawFilter string
	err := s.db.QueryRowContext(ctx, `
		SELECT name, description, filter_json, created_at, updated_at
		FROM saved_views WHERE name = ?`, name,
	).Scan(&v.Name, &v.Description, &rawFilter, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(rawFilter), &v.Filter)
	return &v, nil
}

// ListViews returns all saved views ordered by name.
func (s *Store) ListViews(ctx context.Context) ([]model.SavedView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, description, filter_json, created_at, updated_at
		FROM saved_views ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var views []model.SavedView
	for rows.Next() {
		var v model.SavedView
		var rawFilter string
		if err := rows.Scan(&v.Name, &v.Description, &rawFilter, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(rawFilter), &v.Filter)
		views = append(views, v)
	}
	return views, rows.Err()
}

// Stats returns aggregate counts and unannotated recording IDs.
func (s *Store) Stats(ctx context.Context) (*model.CatalogStats, error) {
	st := &model.CatalogStats{
		BySource:  map[string]int{},
		ByDevice:  map[string]int{},
		ByQuality: map[string]int{},
		ByTag:     map[string]int{},
	}

	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recordings`).Scan(&st.TotalRecordings); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recording_events`).Scan(&st.TotalEvents); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recording_artifacts`).Scan(&st.TotalArtifacts); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM (
			SELECT sha256, MAX(size_bytes) AS size_bytes FROM (
				SELECT sha256, size_bytes FROM recording_files
				UNION ALL
				SELECT sha256, size_bytes FROM recording_artifacts
			) GROUP BY sha256
		)`).Scan(&st.UniqueBlobs, &st.TotalBytes); err != nil {
		return nil, err
	}

	countGroup := func(col string, dst map[string]int) error {
		rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT CASE WHEN %s = '' THEN 'unspecified' ELSE %s END, COUNT(*) FROM recordings GROUP BY 1`, col, col))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				return err
			}
			dst[k] = n
		}
		return rows.Err()
	}

	if err := countGroup("source", st.BySource); err != nil {
		return nil, err
	}
	if err := countGroup("device", st.ByDevice); err != nil {
		return nil, err
	}
	if err := countGroup("quality", st.ByQuality); err != nil {
		return nil, err
	}

	tagRows, err := s.db.QueryContext(ctx, `SELECT tag, COUNT(*) FROM recording_tags GROUP BY tag ORDER BY COUNT(*) DESC, tag ASC`)
	if err != nil {
		return nil, err
	}
	defer tagRows.Close()
	for tagRows.Next() {
		var t string
		var n int
		if err := tagRows.Scan(&t, &n); err != nil {
			return nil, err
		}
		st.ByTag[t] = n
	}
	if err := tagRows.Err(); err != nil {
		return nil, err
	}

	unRows, err := s.db.QueryContext(ctx, `
		SELECT r.id FROM recordings r
		WHERE r.summary = '' OR NOT EXISTS (SELECT 1 FROM recording_tags rt WHERE rt.recording_id = r.id)
		ORDER BY r.id`)
	if err != nil {
		return nil, err
	}
	defer unRows.Close()
	for unRows.Next() {
		var id string
		if err := unRows.Scan(&id); err != nil {
			return nil, err
		}
		st.UnannotatedIDs = append(st.UnannotatedIDs, id)
	}
	return st, unRows.Err()
}

func (s *Store) rebuildFTS(ctx context.Context, tx *sql.Tx, recordingID string) error {
	var source, device, summary, factsJSON, metaJSON string
	if err := tx.QueryRowContext(ctx, `
		SELECT source, device, summary, facts_json, metadata_json FROM recordings WHERE id = ?`, recordingID,
	).Scan(&source, &device, &summary, &factsJSON, &metaJSON); err != nil {
		return err
	}

	var parts []string
	parts = append(parts, recordingID, source, device, summary, factsJSON, metaJSON)

	tagRows, err := tx.QueryContext(ctx, `SELECT tag FROM recording_tags WHERE recording_id = ?`, recordingID)
	if err != nil {
		return err
	}
	for tagRows.Next() {
		var t string
		if err := tagRows.Scan(&t); err != nil {
			_ = tagRows.Close()
			return err
		}
		parts = append(parts, t)
	}
	_ = tagRows.Close()

	evRows, err := tx.QueryContext(ctx, `SELECT kind, summary FROM recording_events WHERE recording_id = ?`, recordingID)
	if err != nil {
		return err
	}
	for evRows.Next() {
		var kind, esum string
		if err := evRows.Scan(&kind, &esum); err != nil {
			_ = evRows.Close()
			return err
		}
		parts = append(parts, kind, esum)
	}
	_ = evRows.Close()

	artRows, err := tx.QueryContext(ctx, `SELECT kind, name FROM recording_artifacts WHERE recording_id = ?`, recordingID)
	if err != nil {
		return err
	}
	for artRows.Next() {
		var kind, name string
		if err := artRows.Scan(&kind, &name); err != nil {
			_ = artRows.Close()
			return err
		}
		parts = append(parts, kind, name)
	}
	_ = artRows.Close()

	if _, err := tx.ExecContext(ctx, `DELETE FROM recordings_fts WHERE recording_id = ?`, recordingID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO recordings_fts (recording_id, text) VALUES (?, ?)`,
		recordingID, strings.Join(parts, " "),
	)
	return err
}
