package inspect

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/foxglove/mcap/go/mcap"
)

// MCAPInspector extracts summary facts from .mcap files without requiring external schemas.
type MCAPInspector struct{}

func (MCAPInspector) Name() string {
	return "mcap"
}

func (MCAPInspector) Matches(filename string) bool {
	return strings.EqualFold(filepath.Ext(filename), ".mcap")
}

func (MCAPInspector) Inspect(path string) (*Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	reader, err := mcap.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	res := &Result{
		Facts:   map[string]any{},
		Metrics: map[string]float64{},
	}

	if hdr := reader.Header(); hdr != nil {
		res.Facts["mcap_profile"] = hdr.Profile
		res.Facts["mcap_library"] = hdr.Library
	}

	info, err := reader.Info()
	if err != nil || info == nil || info.Statistics == nil {
		res.Facts["mcap_indexed"] = false
		return res, nil
	}

	st := info.Statistics
	res.Facts["mcap_indexed"] = true
	res.Facts["mcap_message_count"] = st.MessageCount
	res.Facts["mcap_chunk_count"] = st.ChunkCount
	res.Facts["mcap_channel_count"] = st.ChannelCount
	res.Facts["mcap_attachment_count"] = st.AttachmentCount
	res.Facts["mcap_metadata_count"] = st.MetadataCount
	res.Facts["mcap_start_time_ns"] = st.MessageStartTime
	res.Facts["mcap_end_time_ns"] = st.MessageEndTime

	res.Metrics["mcap_message_count"] = float64(st.MessageCount)
	res.Metrics["mcap_channel_count"] = float64(st.ChannelCount)
	res.Metrics["mcap_attachment_count"] = float64(st.AttachmentCount)

	var durationSec float64
	if st.MessageEndTime > st.MessageStartTime {
		durationSec = float64(st.MessageEndTime-st.MessageStartTime) / 1e9
		res.DurationSec = &durationSec
		res.Metrics["duration_s"] = durationSec
	}

	topics := make([]map[string]any, 0, len(info.Channels))
	var chIDs []uint16
	for id := range info.Channels {
		chIDs = append(chIDs, id)
	}
	sort.Slice(chIDs, func(i, j int) bool { return chIDs[i] < chIDs[j] })

	for _, id := range chIDs {
		ch := info.Channels[id]
		var schemaName, schemaEnc string
		if sc, ok := info.Schemas[ch.SchemaID]; ok && sc != nil {
			schemaName = sc.Name
			schemaEnc = sc.Encoding
		}
		cnt := st.ChannelMessageCounts[ch.ID]
		entry := map[string]any{
			"topic":            ch.Topic,
			"message_encoding": ch.MessageEncoding,
			"schema":           schemaName,
			"schema_encoding":  schemaEnc,
			"message_count":    cnt,
		}
		if durationSec > 0 && cnt > 0 {
			entry["hz"] = float64(cnt) / durationSec
		}
		topics = append(topics, entry)
	}
	res.Facts["mcap_topics"] = topics

	if len(info.AttachmentIndexes) > 0 {
		atts := make([]map[string]any, 0, len(info.AttachmentIndexes))
		for _, att := range info.AttachmentIndexes {
			atts = append(atts, map[string]any{
				"name":       att.Name,
				"media_type": att.MediaType,
				"data_size":  att.DataSize,
			})
		}
		res.Facts["mcap_attachments"] = atts
	}

	if len(info.MetadataIndexes) > 0 {
		metaMap := make(map[string]map[string]string, len(info.MetadataIndexes))
		for _, idx := range info.MetadataIndexes {
			md, mErr := reader.GetMetadata(idx.Offset)
			if mErr == nil && md != nil {
				metaMap[md.Name] = md.Metadata
				if res.CapturedAt == "" {
					for _, key := range []string{"captured_at_utc", "wall_start_utc", "created_at_utc"} {
						if ts := strings.TrimSpace(md.Metadata[key]); ts != "" {
							if _, parseErr := time.Parse(time.RFC3339, ts); parseErr == nil {
								res.CapturedAt = ts
								break
							}
						}
					}
				}
			}
		}
		if len(metaMap) > 0 {
			res.Facts["mcap_metadata"] = metaMap
		}
	}

	return res, nil
}
