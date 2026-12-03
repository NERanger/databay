package inspect

import (
	"path/filepath"
	"strings"
)

const Version = "v1"

// FileInput binds a declared filename in a recording to its immutable blob path on disk.
type FileInput struct {
	Role      string
	Filename  string
	BlobPath  string
	SizeBytes int64
}

// Result holds format-specific facts and numeric metrics extracted from a file.
type Result struct {
	Facts       map[string]any
	Metrics     map[string]float64
	DurationSec *float64
	CapturedAt  string
}

// Inspector extracts metadata from files matching its extension or signature.
type Inspector interface {
	Name() string
	Matches(filename string) bool
	Inspect(path string) (*Result, error)
}

// Registry runs matching inspectors over a recording's files and merges their outputs.
type Registry struct {
	inspectors []Inspector
}

// NewDefaultRegistry returns a Registry preloaded with built-in format inspectors.
func NewDefaultRegistry() *Registry {
	return &Registry{
		inspectors: []Inspector{
			MCAPInspector{},
		},
	}
}

// BundleOutput summarizes merged inspection results across all files in a recording.
type BundleOutput struct {
	InspectorVersion string
	Facts            map[string]any
	Metrics          map[string]float64
	DurationSec      *float64
	CapturedAt       string
}

// InspectBundle runs matching inspectors on each file and merges results deterministically.
func (r *Registry) InspectBundle(files []FileInput) BundleOutput {
	out := BundleOutput{
		InspectorVersion: Version,
		Facts:            map[string]any{},
		Metrics:          map[string]float64{},
	}

	var fileNames []string
	var exts []string
	seenExt := map[string]struct{}{}
	var totalBytes int64
	inspectedBy := map[string]string{}

	for _, f := range files {
		fileNames = append(fileNames, f.Filename)
		totalBytes += f.SizeBytes
		if ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(f.Filename), ".")); ext != "" {
			if _, ok := seenExt[ext]; !ok {
				seenExt[ext] = struct{}{}
				exts = append(exts, ext)
			}
		}

		for _, insp := range r.inspectors {
			if !insp.Matches(f.Filename) {
				continue
			}
			res, err := insp.Inspect(f.BlobPath)
			if err != nil {
				inspectedBy[f.Filename] = insp.Name() + ":error"
				out.Facts[insp.Name()+"_error"] = err.Error()
				continue
			}
			inspectedBy[f.Filename] = insp.Name()
			if res == nil {
				continue
			}
			for k, v := range res.Facts {
				out.Facts[k] = v
			}
			for k, v := range res.Metrics {
				out.Metrics[k] = v
			}
			if out.DurationSec == nil && res.DurationSec != nil {
				d := *res.DurationSec
				out.DurationSec = &d
			}
			if out.CapturedAt == "" && res.CapturedAt != "" {
				out.CapturedAt = res.CapturedAt
			}
		}
	}

	out.Facts["file_count"] = len(files)
	out.Facts["total_bytes"] = totalBytes
	out.Facts["filenames"] = fileNames
	out.Facts["extensions"] = exts
	if len(inspectedBy) > 0 {
		out.Facts["inspectors"] = inspectedBy
	}
	out.Metrics["file_count"] = float64(len(files))
	out.Metrics["total_bytes"] = float64(totalBytes)
	return out
}
