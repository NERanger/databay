package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/NERanger/databay/internal/client"
	"github.com/NERanger/databay/internal/model"
	"github.com/NERanger/databay/internal/server"
)

var version = "0.1.0-dev"

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "serve":
		err = cmdServe(os.Args[2:])
	case "push":
		err = cmdPush(os.Args[2:])
	case "pull":
		err = cmdPull(os.Args[2:])
	case "ls":
		err = cmdList(os.Args[2:])
	case "inspect":
		err = cmdInspect(os.Args[2:])
	case "annotate":
		err = cmdAnnotate(os.Args[2:])
	case "event":
		err = cmdEvent(os.Args[2:])
	case "view":
		err = cmdView(os.Args[2:])
	case "artifact":
		err = cmdArtifact(os.Args[2:])
	case "stats":
		err = cmdStats(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Println("databay", version)
		return
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `databay — self-hosted format-agnostic data vault and MCP catalog

Usage:
  databay serve      Run the HTTP + tus + Streamable MCP server
  databay push       Upload a directory of files and commit a recording
  databay pull       Materialize a recording into local read-through cache
  databay ls         Search and filter recordings
  databay inspect    Show full details for a recording
  databay annotate   Update summary, quality, tags, or metrics
  databay event      Add an event (databay event add <id> ...)
  databay view       List or save named query views (ls | save)
  databay artifact   Attach a derived artifact file (databay artifact push <id> ...)
  databay stats      Show catalog summary counts
  databay version    Print version`)
}

func parseInterspersed(fs *flag.FlagSet, args []string) error {
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flagArgs = append(flagArgs, arg)
			if !strings.Contains(arg, "=") {
				name := strings.TrimLeft(arg, "-")
				f := fs.Lookup(name)
				isBool := false
				if f != nil {
					if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
						isBool = bf.IsBoolFlag()
					}
				}
				if !isBool && f != nil && i+1 < len(args) {
					i++
					flagArgs = append(flagArgs, args[i])
				}
			}
			continue
		}
		posArgs = append(posArgs, arg)
	}
	return fs.Parse(append(flagArgs, posArgs...))
}

func splitCSVEnv(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", envOr("DATABAY_LISTEN", "127.0.0.1:8770"), "HTTP listen address")
	dataDir := fs.String("data-dir", envOr("DATABAY_DATA_DIR", "./data"), "Persistent data directory")
	publicURL := fs.String("public-url", envOr("DATABAY_PUBLIC_URL", ""), "Optional external base URL advertised via /mcp")
	allowInsecure := fs.Bool("allow-insecure-no-auth", false, "Allow non-loopback bind without auth tokens")
	var writeTokens, readTokens, allowedOrigins multiFlag
	fs.Var(&writeTokens, "token", "Bearer token with read+write access (repeatable; or DATABAY_TOKENS)")
	fs.Var(&readTokens, "read-token", "Bearer token with read-only access (repeatable; or DATABAY_READ_TOKENS)")
	fs.Var(&allowedOrigins, "allowed-origin", "Allowed Origin for /mcp (repeatable; or DATABAY_ALLOWED_ORIGINS)")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}

	if len(writeTokens) == 0 {
		writeTokens = splitCSVEnv("DATABAY_TOKENS")
	}
	if len(readTokens) == 0 {
		readTokens = splitCSVEnv("DATABAY_READ_TOKENS")
	}
	if len(allowedOrigins) == 0 {
		allowedOrigins = splitCSVEnv("DATABAY_ALLOWED_ORIGINS")
	}

	authCfg := server.AuthConfig{
		ReadTokens:          readTokens,
		WriteTokens:         writeTokens,
		AllowInsecureNoAuth: *allowInsecure,
		AllowedOrigins:      allowedOrigins,
	}
	if err := server.ValidateBindSecurity(*listen, authCfg); err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv, err := server.New(server.Config{
		DataDir:   *dataDir,
		Version:   version,
		PublicURL: *publicURL,
		Auth:      authCfg,
		Logger:    logger,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("databay listening", "addr", *listen, "data_dir", *dataDir)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpSrv.Shutdown(ctx)
	}
}

func newClientFromFlags(urlFlag, tokenFlag, cacheFlag string) (*client.Client, error) {
	return client.New(client.Config{
		BaseURL:  urlFlag,
		Token:    tokenFlag,
		CacheDir: cacheFlag,
	})
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func cmdPush(args []string) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL (or DATABAY_URL)")
	token := fs.String("token", "", "Bearer token (or DATABAY_TOKEN)")
	id := fs.String("id", "", "Recording ID (defaults to directory basename)")
	source := fs.String("source", "", "Source label (e.g. benchmark, field, sim)")
	device := fs.String("device", "", "Device identifier")
	duration := fs.Float64("duration", 0, "Optional recording duration in seconds")
	factsFile := fs.String("facts-file", "", "Optional JSON object file of domain facts")
	quality := fs.String("quality", "", "Quality: gold, usable, noisy, broken")
	summary := fs.String("summary", "", "One-line recording summary")
	jsonOut := fs.Bool("json", false, "Print JSON output")
	var tags, metrics multiFlag
	fs.Var(&tags, "tag", "Tag to apply (repeatable)")
	fs.Var(&metrics, "metric", "Metric k=v (repeatable)")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: databay push <dir> [flags]")
	}
	dir := fs.Arg(0)

	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	var durationPtr *float64
	if visited["duration"] {
		durationPtr = duration
	}
	var factsMap map[string]any
	if *factsFile != "" {
		raw, err := os.ReadFile(*factsFile)
		if err != nil {
			return fmt.Errorf("read --facts-file: %w", err)
		}
		if err := json.Unmarshal(raw, &factsMap); err != nil {
			return fmt.Errorf("parse --facts-file: %w", err)
		}
	}

	metricMap, err := parseMetricAssignments(metrics)
	if err != nil {
		return err
	}
	cl, err := newClientFromFlags(*baseURL, *token, "")
	if err != nil {
		return err
	}
	res, err := cl.PushDir(context.Background(), *id, dir, client.PushOptions{
		Source:      *source,
		Device:      *device,
		DurationSec: durationPtr,
		Quality:     model.Quality(*quality),
		Summary:     *summary,
		Tags:        tags,
		Facts:       factsMap,
		Metrics:     metricMap,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(res)
	}
	fmt.Printf("committed %s (uploaded=%d [%d bytes], dedup_skipped=%d [%d bytes])\n",
		res.Recording.ID, res.UploadedFiles, res.BytesUploaded, res.SkippedFiles, res.BytesSkipped)
	return nil
}

func cmdPull(args []string) error {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL (or DATABAY_URL)")
	token := fs.String("token", "", "Bearer token (or DATABAY_TOKEN)")
	cacheDir := fs.String("cache-dir", "", "Local cache root (or DATABAY_CACHE_DIR)")
	destDir := fs.String("out", "", "Explicit output directory instead of read-through cache")
	includeArtifacts := fs.Bool("artifacts", false, "Also pull attached artifacts")
	jsonOut := fs.Bool("json", false, "Print JSON output")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: databay pull <recording_id> [flags]")
	}
	cl, err := newClientFromFlags(*baseURL, *token, *cacheDir)
	if err != nil {
		return err
	}
	res, err := cl.Pull(context.Background(), fs.Arg(0), client.PullOptions{
		DestDir:          *destDir,
		IncludeArtifacts: *includeArtifacts,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(res)
	}
	fmt.Fprintf(os.Stderr, "materialized %s (downloaded=%d [%d bytes], cached=%d)\n",
		res.Recording.ID, res.DownloadedFiles, res.BytesDownloaded, res.CachedFiles)
	fmt.Println(res.Dir)
	return nil
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL (or DATABAY_URL)")
	token := fs.String("token", "", "Bearer token (or DATABAY_TOKEN)")
	query := fs.String("query", "", "Full-text search query")
	source := fs.String("source", "", "Filter by source")
	device := fs.String("device", "", "Filter by device")
	quality := fs.String("quality", "", "Filter by quality")
	includeBroken := fs.Bool("include-broken", false, "Include recordings marked broken")
	view := fs.String("view", "", "Apply saved view")
	hasEvent := fs.String("has-event", "", "Require event kind")
	hasArtifact := fs.String("has-artifact", "", "Require artifact kind")
	limit := fs.Int("limit", 100, "Max results")
	jsonOut := fs.Bool("json", false, "Print JSON output")
	var tags, metricExprs multiFlag
	fs.Var(&tags, "tag", "Filter by tag (repeatable, AND)")
	fs.Var(&metricExprs, "metric", "Filter by metric expression e.g. gnss_max_gap_s>=10")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}

	var mfs []model.MetricFilter
	for _, expr := range metricExprs {
		mf, err := parseMetricExprCLI(expr)
		if err != nil {
			return err
		}
		mfs = append(mfs, mf)
	}

	cl, err := newClientFromFlags(*baseURL, *token, "")
	if err != nil {
		return err
	}
	recs, err := cl.List(context.Background(), model.ListFilter{
		Query:           *query,
		Tags:            tags,
		Source:          *source,
		Device:          *device,
		Quality:         model.Quality(*quality),
		IncludeBroken:   *includeBroken,
		View:            *view,
		HasEventKind:    *hasEvent,
		HasArtifactKind: *hasArtifact,
		MetricFilters:   mfs,
		Limit:           *limit,
	})
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(recs)
	}

	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSOURCE\tDEVICE\tQUALITY\tDUR(s)\tTAGS\tSUMMARY")
	for _, r := range recs {
		dur := "-"
		if r.DurationSec != nil {
			dur = fmt.Sprintf("%.1f", *r.DurationSec)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.ID, emptyDash(r.Source), emptyDash(r.Device), r.Quality, dur,
			emptyDash(strings.Join(r.Tags, ",")), r.Summary)
	}
	return tw.Flush()
}

func cmdInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL (or DATABAY_URL)")
	token := fs.String("token", "", "Bearer token (or DATABAY_TOKEN)")
	jsonOut := fs.Bool("json", false, "Print JSON output")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: databay inspect <recording_id> [--json]")
	}
	cl, err := newClientFromFlags(*baseURL, *token, "")
	if err != nil {
		return err
	}
	rec, err := cl.Get(context.Background(), fs.Arg(0))
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(rec)
	}
	return printJSON(rec)
}

func cmdAnnotate(args []string) error {
	fs := flag.NewFlagSet("annotate", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL (or DATABAY_URL)")
	token := fs.String("token", "", "Bearer token (or DATABAY_TOKEN)")
	source := fs.String("source", "", "Set source")
	device := fs.String("device", "", "Set device")
	quality := fs.String("quality", "", "Set quality: gold, usable, noisy, broken")
	summary := fs.String("summary", "", "Set summary")
	jsonOut := fs.Bool("json", false, "Print JSON output")
	var addTags, removeTags, metrics multiFlag
	fs.Var(&addTags, "add-tag", "Add tag (repeatable)")
	fs.Var(&removeTags, "remove-tag", "Remove tag (repeatable)")
	fs.Var(&metrics, "metric", "Set metric k=v (repeatable)")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: databay annotate <recording_id> [flags]")
	}

	req := model.AnnotateRequest{
		AddTags:    addTags,
		RemoveTags: removeTags,
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if visited["source"] {
		req.Source = source
	}
	if visited["device"] {
		req.Device = device
	}
	if visited["quality"] {
		q := model.Quality(*quality)
		req.Quality = &q
	}
	if visited["summary"] {
		req.Summary = summary
	}
	if len(metrics) > 0 {
		m, err := parseMetricAssignments(metrics)
		if err != nil {
			return err
		}
		req.SetMetrics = m
	}

	cl, err := newClientFromFlags(*baseURL, *token, "")
	if err != nil {
		return err
	}
	rec, err := cl.Annotate(context.Background(), fs.Arg(0), req)
	if err != nil {
		return err
	}
	if *jsonOut {
		return printJSON(rec)
	}
	fmt.Printf("updated %s (quality=%s, tags=%v)\n", rec.ID, rec.Quality, rec.Tags)
	return nil
}

func cmdEvent(args []string) error {
	if len(args) < 1 || args[0] != "add" {
		return errors.New("usage: databay event add <recording_id> --kind <kind> [flags]")
	}
	fs := flag.NewFlagSet("event add", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL (or DATABAY_URL)")
	token := fs.String("token", "", "Bearer token (or DATABAY_TOKEN)")
	kind := fs.String("kind", "", "Event kind (required)")
	tStart := fs.Float64("start", 0, "Event start time in seconds")
	tEnd := fs.Float64("end", 0, "Event end time in seconds")
	summary := fs.String("summary", "", "Event summary")
	author := fs.String("author", "", "Event author")
	if err := parseInterspersed(fs, args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 1 || *kind == "" {
		return errors.New("usage: databay event add <recording_id> --kind <kind> [--start s] [--end s] [--summary text]")
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	req := model.AddEventRequest{
		Kind:    *kind,
		Summary: *summary,
		Author:  *author,
	}
	if visited["start"] {
		req.TStartSec = tStart
	}
	if visited["end"] {
		req.TEndSec = tEnd
	}
	cl, err := newClientFromFlags(*baseURL, *token, "")
	if err != nil {
		return err
	}
	ev, err := cl.AddEvent(context.Background(), fs.Arg(0), req)
	if err != nil {
		return err
	}
	return printJSON(ev)
}

func cmdView(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: databay view <ls|save> ...")
	}
	switch args[0] {
	case "ls":
		fs := flag.NewFlagSet("view ls", flag.ContinueOnError)
		baseURL := fs.String("url", "", "Databay server URL")
		token := fs.String("token", "", "Bearer token")
		if err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		cl, err := newClientFromFlags(*baseURL, *token, "")
		if err != nil {
			return err
		}
		views, err := cl.ListViews(context.Background())
		if err != nil {
			return err
		}
		return printJSON(views)
	case "save":
		fs := flag.NewFlagSet("view save", flag.ContinueOnError)
		baseURL := fs.String("url", "", "Databay server URL")
		token := fs.String("token", "", "Bearer token")
		desc := fs.String("desc", "", "View description")
		query := fs.String("query", "", "FTS query")
		source := fs.String("source", "", "Source filter")
		device := fs.String("device", "", "Device filter")
		var tags, metricExprs multiFlag
		fs.Var(&tags, "tag", "Tag filter (repeatable)")
		fs.Var(&metricExprs, "metric", "Metric filter e.g. gnss_max_gap_s>=10")
		if err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: databay view save <name> [flags]")
		}
		var mfs []model.MetricFilter
		for _, expr := range metricExprs {
			mf, err := parseMetricExprCLI(expr)
			if err != nil {
				return err
			}
			mfs = append(mfs, mf)
		}
		cl, err := newClientFromFlags(*baseURL, *token, "")
		if err != nil {
			return err
		}
		v, err := cl.SaveView(context.Background(), model.SavedView{
			Name:        fs.Arg(0),
			Description: *desc,
			Filter: model.ListFilter{
				Query:         *query,
				Tags:          tags,
				Source:        *source,
				Device:        *device,
				MetricFilters: mfs,
			},
		})
		if err != nil {
			return err
		}
		return printJSON(v)
	default:
		return errors.New("usage: databay view <ls|save> ...")
	}
}

func cmdArtifact(args []string) error {
	if len(args) < 1 || args[0] != "push" {
		return errors.New("usage: databay artifact push <recording_id> --kind <kind> --file <path> [--name <name>]")
	}
	fs := flag.NewFlagSet("artifact push", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL")
	token := fs.String("token", "", "Bearer token")
	kind := fs.String("kind", "", "Artifact kind (required)")
	name := fs.String("name", "", "Artifact name (defaults to filename)")
	filePath := fs.String("file", "", "Local artifact path (required)")
	if err := parseInterspersed(fs, args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 1 || *kind == "" || *filePath == "" {
		return errors.New("usage: databay artifact push <recording_id> --kind <kind> --file <path> [--name <name>]")
	}
	cl, err := newClientFromFlags(*baseURL, *token, "")
	if err != nil {
		return err
	}
	art, err := cl.PushArtifact(context.Background(), fs.Arg(0), *kind, *name, *filePath, nil)
	if err != nil {
		return err
	}
	return printJSON(art)
}

func cmdStats(args []string) error {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	baseURL := fs.String("url", "", "Databay server URL")
	token := fs.String("token", "", "Bearer token")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	cl, err := newClientFromFlags(*baseURL, *token, "")
	if err != nil {
		return err
	}
	st, err := cl.Stats(context.Background())
	if err != nil {
		return err
	}
	return printJSON(st)
}

func parseMetricAssignments(items []string) (map[string]float64, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make(map[string]float64, len(items))
	for _, item := range items {
		k, vStr, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("invalid --metric %q (expected key=value)", item)
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(vStr), 64)
		if err != nil {
			return nil, fmt.Errorf("invalid metric value in %q: %w", item, err)
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

func parseMetricExprCLI(expr string) (model.MetricFilter, error) {
	for _, op := range []string{">=", "<=", "!=", "=", ">", "<"} {
		if idx := strings.Index(expr, op); idx > 0 {
			k := strings.TrimSpace(expr[:idx])
			v, err := strconv.ParseFloat(strings.TrimSpace(expr[idx+len(op):]), 64)
			if err != nil || k == "" {
				return model.MetricFilter{}, fmt.Errorf("invalid metric filter %q", expr)
			}
			return model.MetricFilter{Key: k, Op: op, Value: v}, nil
		}
	}
	return model.MetricFilter{}, fmt.Errorf("invalid metric filter %q", expr)
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
