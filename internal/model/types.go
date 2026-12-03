package model

// Quality classifies recording usability.
type Quality string

const (
	QualityGold   Quality = "gold"
	QualityUsable Quality = "usable"
	QualityNoisy  Quality = "noisy"
	QualityBroken Quality = "broken"
)

// ValidQuality returns true if q is one of the allowed quality values.
func ValidQuality(q Quality) bool {
	switch q {
	case QualityGold, QualityUsable, QualityNoisy, QualityBroken:
		return true
	default:
		return false
	}
}

// FileEntry describes one immutable file belonging to a recording.
type FileEntry struct {
	Role        string `json:"role"`
	Filename    string `json:"filename"`
	SHA256      string `json:"sha256"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type,omitempty"`
}

// Artifact describes a derived file attached to a recording (e.g. reference trajectory, report).
type Artifact struct {
	ID        int64          `json:"id"`
	Recording string         `json:"recording_id"`
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	SHA256    string         `json:"sha256"`
	SizeBytes int64          `json:"size_bytes"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt string         `json:"created_at"`
}

// Event describes a time-bounded or point annotation on a recording.
type Event struct {
	ID        int64          `json:"id"`
	Recording string         `json:"recording_id"`
	Kind      string         `json:"kind"`
	TStartSec *float64       `json:"t_start_s,omitempty"`
	TEndSec   *float64       `json:"t_end_s,omitempty"`
	Summary   string         `json:"summary"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	Author    string         `json:"author,omitempty"`
	CreatedAt string         `json:"created_at"`
}

// Recording is the primary format-agnostic bundle in databay.
type Recording struct {
	ID               string             `json:"id"`
	Fingerprint      string             `json:"fingerprint"`
	Source           string             `json:"source,omitempty"`
	Device           string             `json:"device,omitempty"`
	DurationSec      *float64           `json:"duration_s,omitempty"`
	CapturedAt       string             `json:"captured_at,omitempty"`
	Quality          Quality            `json:"quality"`
	Summary          string             `json:"summary,omitempty"`
	InspectorVersion string             `json:"inspector_version,omitempty"`
	Facts            map[string]any     `json:"facts,omitempty"`
	Metadata         map[string]any     `json:"metadata,omitempty"`
	Tags             []string           `json:"tags,omitempty"`
	Metrics          map[string]float64 `json:"metrics,omitempty"`
	Files            []FileEntry        `json:"files,omitempty"`
	Artifacts        []Artifact         `json:"artifacts,omitempty"`
	Events           []Event            `json:"events,omitempty"`
	CreatedAt        string             `json:"created_at"`
	UpdatedAt        string             `json:"updated_at"`
}

// MetricFilter expresses a numeric comparison on recording_metrics.
type MetricFilter struct {
	Key   string  `json:"key"`
	Op    string  `json:"op"`
	Value float64 `json:"value"`
}

// ValidMetricOp reports whether op is a supported numeric comparison operator.
func ValidMetricOp(op string) bool {
	switch op {
	case "=", "!=", "<", "<=", ">", ">=":
		return true
	default:
		return false
	}
}

// ListFilter narrows recording queries.
type ListFilter struct {
	Query           string         `json:"query,omitempty"`
	Tags            []string       `json:"tags,omitempty"`
	AnyTags         []string       `json:"any_tags,omitempty"`
	Source          string         `json:"source,omitempty"`
	Device          string         `json:"device,omitempty"`
	Quality         Quality        `json:"quality,omitempty"`
	IncludeBroken   bool           `json:"include_broken,omitempty"`
	HasArtifactKind string         `json:"has_artifact_kind,omitempty"`
	HasEventKind    string         `json:"has_event_kind,omitempty"`
	MinDurationSec  *float64       `json:"min_duration_s,omitempty"`
	MaxDurationSec  *float64       `json:"max_duration_s,omitempty"`
	MetricFilters   []MetricFilter `json:"metric_filters,omitempty"`
	View            string         `json:"view,omitempty"`
	Limit           int            `json:"limit,omitempty"`
	Offset          int            `json:"offset,omitempty"`
}

// SavedView stores a named reusable ListFilter slice.
type SavedView struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	Filter      ListFilter `json:"filter"`
	CreatedAt   string     `json:"created_at"`
	UpdatedAt   string     `json:"updated_at"`
}

// CommitRequest declares all files and optional initial metadata for a recording.
type CommitRequest struct {
	Source      string             `json:"source,omitempty"`
	Device      string             `json:"device,omitempty"`
	DurationSec *float64           `json:"duration_s,omitempty"`
	CapturedAt  string             `json:"captured_at,omitempty"`
	Quality     Quality            `json:"quality,omitempty"`
	Summary     string             `json:"summary,omitempty"`
	Tags        []string           `json:"tags,omitempty"`
	Facts       map[string]any     `json:"facts,omitempty"`
	Metrics     map[string]float64 `json:"metrics,omitempty"`
	Metadata    map[string]any     `json:"metadata,omitempty"`
	Files       []FileEntry        `json:"files"`
}

// AnnotateRequest updates mutable human/agent annotations on an existing recording.
type AnnotateRequest struct {
	Source        *string            `json:"source,omitempty"`
	Device        *string            `json:"device,omitempty"`
	Quality       *Quality           `json:"quality,omitempty"`
	Summary       *string            `json:"summary,omitempty"`
	AddTags       []string           `json:"add_tags,omitempty"`
	RemoveTags    []string           `json:"remove_tags,omitempty"`
	SetMetrics    map[string]float64 `json:"set_metrics,omitempty"`
	DeleteMetrics []string           `json:"delete_metrics,omitempty"`
	MergeMetadata map[string]any     `json:"merge_metadata,omitempty"`
}

// AddEventRequest creates an event attached to a recording.
type AddEventRequest struct {
	Kind      string         `json:"kind"`
	TStartSec *float64       `json:"t_start_s,omitempty"`
	TEndSec   *float64       `json:"t_end_s,omitempty"`
	Summary   string         `json:"summary"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	Author    string         `json:"author,omitempty"`
}

// RegisterArtifactRequest links an already-uploaded blob as a recording artifact.
type RegisterArtifactRequest struct {
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	SHA256    string         `json:"sha256"`
	SizeBytes int64          `json:"size_bytes,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// CatalogStats summarizes the contents and annotation coverage of the vault.
type CatalogStats struct {
	TotalRecordings int            `json:"total_recordings"`
	TotalBytes      int64          `json:"total_bytes"`
	UniqueBlobs     int            `json:"unique_blobs"`
	TotalEvents     int            `json:"total_events"`
	TotalArtifacts  int            `json:"total_artifacts"`
	BySource        map[string]int `json:"by_source"`
	ByDevice        map[string]int `json:"by_device"`
	ByQuality       map[string]int `json:"by_quality"`
	ByTag           map[string]int `json:"by_tag"`
	UnannotatedIDs  []string       `json:"unannotated_ids"`
}
