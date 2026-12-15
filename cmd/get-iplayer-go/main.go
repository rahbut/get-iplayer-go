package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
)

//go:embed templates/*
var resources embed.FS

var t = template.Must(template.ParseFS(resources, "templates/*"))

// Concurrent segments per stream is fixed at 5

// ensureDownloadDir creates the downloads directory if it doesn't exist
func ensureDownloadDir() error {
	downloadDir := "downloads"
	if err := os.MkdirAll(downloadDir, 0755); err != nil {
		return fmt.Errorf("failed to create downloads directory: %v", err)
	}
	return nil
}

// getDownloadPath returns the full path for a filename in the downloads directory
func getDownloadPath(filename string) string {
	return filepath.Join("downloads", filename)
}

func printUsage() {
	fmt.Println("Usage: get-iplayer-go <PID or URL>")
	fmt.Println("       get-iplayer-go search [options] <query>")
	fmt.Println("       get-iplayer-go browse [options] [category]")
	fmt.Println("       get-iplayer-go episodes [options] <PID or URL>")
	fmt.Println("       get-iplayer-go web")
	fmt.Println("")
	fmt.Println("Commands:")
	fmt.Println("  <PID or URL>  Download an episode by PID or BBC iPlayer/Sounds URL.")
	fmt.Println("  search        Search BBC iPlayer & BBC Sounds (non-interactive).")
	fmt.Println("  browse        List categories or browse programmes in a category (non-interactive).")
	fmt.Println("  episodes      List episodes for a brand/series PID or URL (non-interactive).")
	fmt.Println("  web           Start the web server interface.")
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "-h", "--help", "help":
		printUsage()
		return
	case "web":
		startWebServer()
		return
	case "search":
		runSearchCLI(os.Args[2:])
		return
	case "browse":
		runBrowseCLI(os.Args[2:])
		return
	case "episodes":
		runEpisodesCLI(os.Args[2:])
		return
	}

	flag.Parse()
	args := flag.Args()
	if len(args) < 1 {
		printUsage()
		os.Exit(1)
	}

	input := args[0]
	fmt.Printf("get-iplayer-go %s (%s)\n", Version, BuildTime)
	runCLI(input)
}

func writeSearchResults(w io.Writer, results []SearchResult, asJSON, quiet bool) error {
	if asJSON {
		if results == nil {
			results = []SearchResult{}
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	}
	if quiet {
		for _, r := range results {
			fmt.Fprintln(w, r.PID)
		}
		return nil
	}
	if len(results) == 0 {
		fmt.Fprintln(w, "No results found.")
		return nil
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PID\tTYPE\tKIND\tEPS\tCHANNEL\tTITLE")
	for _, r := range results {
		eps := "-"
		if r.EpisodeCount > 0 {
			eps = strconv.Itoa(r.EpisodeCount)
		}
		channel := r.Channel
		if channel == "" {
			channel = "-"
		}
		title := r.Title
		if r.Subtitle != "" && !strings.EqualFold(r.Title, r.Subtitle) {
			title = fmt.Sprintf("%s — %s", r.Title, r.Subtitle)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.PID, r.MediaType, r.Kind, eps, channel, title)
	}
	return tw.Flush()
}

func writeSeriesEpisodes(w io.Writer, series *SeriesResult, asJSON, quiet bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(series)
	}
	if quiet {
		for _, ep := range series.Episodes {
			fmt.Fprintln(w, ep.ID)
		}
		return nil
	}

	if series.Title != "" {
		fmt.Fprintln(w, series.Title)
	}
	if len(series.Slices) > 1 {
		sliceLabels := make([]string, 0, len(series.Slices))
		for _, s := range series.Slices {
			label := fmt.Sprintf("%s (%s)", s.Title, s.ID)
			if s.ID == series.CurrentSliceID {
				label += " *"
			}
			sliceLabels = append(sliceLabels, label)
		}
		fmt.Fprintf(w, "Seasons: %s\n", strings.Join(sliceLabels, ", "))
	}
	if series.Title != "" || len(series.Slices) > 1 {
		fmt.Fprintln(w)
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PID\tDATE\tDURATION\tTITLE\tSUBTITLE")
	for _, ep := range series.Episodes {
		date := ep.ReleaseDate
		if date == "" {
			date = "-"
		}
		dur := ep.Duration
		if dur == "" {
			dur = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", ep.ID, date, dur, ep.Title, ep.Subtitle)
	}
	return tw.Flush()
}

func writeBrowseCategories(w io.Writer, categories []BrowseCategory, asJSON, quiet bool) error {
	if asJSON {
		if categories == nil {
			categories = []BrowseCategory{}
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(categories)
	}
	if quiet {
		for _, c := range categories {
			fmt.Fprintln(w, c.ID)
		}
		return nil
	}
	if len(categories) == 0 {
		fmt.Fprintln(w, "No categories found.")
		return nil
	}

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tTYPE\tTITLE")
	for _, c := range categories {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", c.ID, c.MediaType, c.Title)
	}
	return tw.Flush()
}

func runBrowseCLI(args []string) {
	fs := flag.NewFlagSet("browse", flag.ExitOnError)
	mediaType := fs.String("type", "tv", "Media type to browse: tv or radio")
	page := fs.Int("page", 1, "Page number to fetch")
	limit := fs.Int("limit", defaultBrowseLimit, "Maximum number of programmes per page")
	asJSON := fs.Bool("json", false, "Output results as JSON")
	quiet := fs.Bool("q", false, "Output only IDs/PIDs, one per line")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: get-iplayer-go browse [options] [category]")
		fmt.Fprintln(os.Stderr, "\nOmit [category] to list available categories.")
		fmt.Fprintln(os.Stderr, "\nOptions:")
		fs.PrintDefaults()
	}

	_ = fs.Parse(args)

	if fs.NArg() == 0 {
		categories, err := FetchBrowseCategories(*mediaType)
		if err != nil {
			log.Fatalf("Browse error: %v", err)
		}
		if err := writeBrowseCategories(os.Stdout, categories, *asJSON, *quiet); err != nil {
			log.Fatalf("Output error: %v", err)
		}
		return
	}

	categoryID := strings.TrimSpace(fs.Arg(0))
	pageResult, err := FetchBrowseCategory(*mediaType, categoryID, *page, *limit)
	if err != nil {
		log.Fatalf("Browse error: %v", err)
	}

	if err := writeSearchResults(os.Stdout, pageResult.Results, *asJSON, *quiet); err != nil {
		log.Fatalf("Output error: %v", err)
	}
}

func runSearchCLI(args []string) {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	mediaType := fs.String("type", "all", "Filter by media type: all, tv, or radio")
	limit := fs.Int("limit", defaultSearchLimit, "Maximum number of results to return")
	asJSON := fs.Bool("json", false, "Output results as JSON")
	quiet := fs.Bool("q", false, "Output only PIDs, one per line")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: get-iplayer-go search [options] <query>")
		fmt.Fprintln(os.Stderr, "\nOptions:")
		fs.PrintDefaults()
	}

	_ = fs.Parse(args)
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		fs.Usage()
		os.Exit(1)
	}

	results, err := SearchBBC(query, *mediaType, *limit)
	if err != nil {
		log.Fatalf("Search error: %v", err)
	}

	if err := writeSearchResults(os.Stdout, results, *asJSON, *quiet); err != nil {
		log.Fatalf("Output error: %v", err)
	}
}

func runEpisodesCLI(args []string) {
	fs := flag.NewFlagSet("episodes", flag.ExitOnError)
	season := fs.String("season", "", "Optional iPlayer season/slice ID to load")
	asJSON := fs.Bool("json", false, "Output episodes as JSON")
	quiet := fs.Bool("q", false, "Output only episode PIDs, one per line")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: get-iplayer-go episodes [options] <PID or URL>")
		fmt.Fprintln(os.Stderr, "\nOptions:")
		fs.PrintDefaults()
	}

	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		fs.Usage()
		os.Exit(1)
	}

	input := strings.TrimSpace(fs.Arg(0))
	series, isSeries, pid, pidType, _, err := TryFetchSeries(input)
	if err != nil {
		log.Fatalf("Error fetching episodes: %v", err)
	}
	if !isSeries {
		log.Fatalf("PID %s is a '%s', not a brand or series. Download it directly with: get-iplayer-go %s", pid, pidType, pid)
	}
	if series == nil || len(series.Episodes) == 0 {
		log.Fatalf("No episodes found for %s", input)
	}

	if targetSeason := strings.TrimSpace(*season); targetSeason != "" && targetSeason != series.CurrentSliceID {
		if series.BaseURL == "" {
			log.Fatalf("Season selection is not available for %s", input)
		}
		seasonURL := fmt.Sprintf("%s?seriesId=%s", series.BaseURL, url.QueryEscape(targetSeason))
		seasonSeries, fetchErr := FetchSeriesResult(seasonURL)
		if fetchErr != nil {
			log.Fatalf("Error fetching season %q: %v", targetSeason, fetchErr)
		}
		if seasonSeries.Title == "" {
			seasonSeries.Title = series.Title
		}
		series = seasonSeries
	}

	if err := writeSeriesEpisodes(os.Stdout, series, *asJSON, *quiet); err != nil {
		log.Fatalf("Output error: %v", err)
	}
}

func runCLI(input string) {
	// Ensure downloads directory exists
	if err := ensureDownloadDir(); err != nil {
		log.Fatalf("Error creating downloads directory: %v", err)
	}

	pid, err := ResolvePID(input)
	if err != nil {
		if !strings.HasPrefix(strings.TrimSpace(input), "http://") && !strings.HasPrefix(strings.TrimSpace(input), "https://") {
			log.Fatalf("Error resolving PID: %v (to search by name, run: get-iplayer-go search %q)", err, input)
		}
		log.Fatalf("Error resolving PID: %v", err)
	}
	fmt.Printf("Resolved PID: %s\n", pid)

	fmt.Println("Searching for streams...")
	streams, err := FindStreams(pid)
	if err != nil {
		log.Fatalf("Error finding streams: %v", err)
	}

	if len(streams) == 0 {
		log.Fatalf("No streams found for PID: %s", pid)
	}

	// Count streams by format
	dashCount, hlsCount := countStreamsByFormat(streams)
	formatBreakdown := ""
	if dashCount > 0 && hlsCount > 0 {
		formatBreakdown = fmt.Sprintf(" (%d dash, %d hls)", dashCount, hlsCount)
	} else if dashCount > 0 {
		formatBreakdown = fmt.Sprintf(" (%d dash)", dashCount)
	} else if hlsCount > 0 {
		formatBreakdown = fmt.Sprintf(" (%d hls)", hlsCount)
	}

	// Best stream is already first due to sorting
	bestStream := streams[0]
	mediaType := bestStream.MediaType
	if mediaType == "" {
		mediaType = "video"
	}

	fmt.Printf("Found %d streams%s, selecting best quality: %s @ %d kbps (%s)\n",
		len(streams), formatBreakdown, bestStream.Resolution, bestStream.Bitrate, bestStream.Format)

	// Generate human-readable filename if metadata available, otherwise use PID
	filename := generateFilenameForMedia(pid, bestStream.Metadata, mediaType)
	fullPath := getDownloadPath(filename)
	fmt.Printf("\nStarting download to %s...\n", fullPath)

	// Use 5 concurrent segments initially per stream for video+audio (dynamically scales to 10),
	// or 10 concurrent segments directly for audio-only downloads.
	const concurrentSegments = 5
	if mediaType == "audio" {
		if err := DownloadAudioStream(bestStream.AudioURL, fullPath, concurrentSegments*2); err != nil {
			log.Fatalf("Download failed: %v", err)
		}
	} else {
		if err := DownloadStream(bestStream.URL, bestStream.AudioURL, bestStream.SubtitleURL, fullPath, concurrentSegments); err != nil {
			log.Fatalf("Download failed: %v", err)
		}
	}

	fmt.Println("\nDownload complete!")

	// Tag the file with metadata if available
	if bestStream.Metadata != nil {
		fmt.Println("\nAdding metadata tags...")
		if err := TagMediaFile(fullPath, bestStream.Metadata, bestStream.Resolution, mediaType); err != nil {
			fmt.Printf("Warning: Tagging failed: %v\n", err)
			fmt.Println("(File downloaded successfully, but without metadata tags)")
		} else {
			fmt.Println("Metadata tagging complete!")
		}
	} else {
		fmt.Println("\nNo metadata available for tagging")
	}

	fmt.Println("\nAll done!")
}

func sanitizeFilenamePart(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, " ", ".")
	value = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return -1
		}
		return r
	}, value)
	value = strings.Trim(value, ".")
	for strings.Contains(value, "..") {
		value = strings.ReplaceAll(value, "..", ".")
	}
	return value
}

// generateFilename creates a human-readable .mp4 filename from metadata.
func generateFilename(pid string, metadata *ProgrammeMetadata) string {
	return generateFilenameForMedia(pid, metadata, "video")
}

// generateFilenameForMedia creates a human-readable filename from metadata with the
// appropriate extension (.m4a for audio, .mp4 for video).
// Format priority:
//  1. Show.Name.SxxExx.<ext> (when show, series, and episode numbers are all present)
//  2. Show.Name.Episode.Title.<ext> (for specials, radio shows, and single-series shows without series numbers)
//  3. Show.Name.<ext> or Episode.Title.<ext> (for standalone films and one-offs)
//  4. PID.<ext> (when metadata is unavailable)
//
// NOTE: Series number comes from BBC metadata which may occasionally be incorrect.
func generateFilenameForMedia(pid string, metadata *ProgrammeMetadata, mediaType string) string {
	ext := "mp4"
	if mediaType == "audio" {
		ext = "m4a"
	}

	if metadata == nil {
		return fmt.Sprintf("%s.%s", pid, ext)
	}

	showName := sanitizeFilenamePart(metadata.ShowName)
	episodeTitle := sanitizeFilenamePart(metadata.EpisodeTitle)

	if showName != "" && metadata.SeriesNum > 0 && metadata.EpisodeNum > 0 {
		return fmt.Sprintf("%s.S%02dE%02d.%s", showName, metadata.SeriesNum, metadata.EpisodeNum, ext)
	}

	if showName != "" && episodeTitle != "" && !strings.EqualFold(showName, episodeTitle) {
		return fmt.Sprintf("%s.%s.%s", showName, episodeTitle, ext)
	}

	if showName != "" {
		return fmt.Sprintf("%s.%s", showName, ext)
	}

	if episodeTitle != "" {
		return fmt.Sprintf("%s.%s", episodeTitle, ext)
	}

	return fmt.Sprintf("%s.%s", pid, ext)
}

// countStreamsByFormat returns counts of streams by format type
func countStreamsByFormat(streams []StreamInfo) (dash int, hls int) {
	for _, s := range streams {
		if s.Format == "dash" {
			dash++
		} else if s.Format == "hls" {
			hls++
		}
	}
	return dash, hls
}

// --- Web Server Logic (Preserved but secondary) ---

func startWebServer() {
	// Start WebSocket hub
	go hub.Run()

	port := os.Getenv("PORT")
	if port == "" {
		port = "7373"
	}

	http.HandleFunc("/", indexHandler)
	http.HandleFunc("/search", searchHandler)
	http.HandleFunc("/browse", browseHandler)
	http.HandleFunc("/process", processHandler)
	http.HandleFunc("/download", downloadHandler)
	http.HandleFunc("/ws", HandleWebSocket)
	http.HandleFunc("/cancel", cancelHandler)

	fmt.Printf("Starting server on http://localhost:%s\n", port)
	fmt.Printf("Open your browser and navigate to: http://localhost:%s\n", port)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		log.Fatal(err)
	}
}

var (
	BuildTime = "development"
	Version   = "dev"
)

type PageData struct {
	PID        string
	BestStream *StreamInfo
	Error      string
	BuildTime  string
	Version    string
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	t.ExecuteTemplate(w, "index.html", PageData{
		BuildTime: BuildTime,
		Version:   Version,
	})
}

func searchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "Please enter a search term",
		})
		return
	}

	mediaType, err := normalizeSearchType(r.URL.Query().Get("type"))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": err.Error(),
		})
		return
	}
	limit := defaultSearchLimit
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			if parsed > 50 {
				parsed = 50
			}
			limit = parsed
		}
	}

	results, err := SearchBBC(query, mediaType, limit)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": fmt.Sprintf("Search failed: %v", err),
		})
		return
	}
	if results == nil {
		results = []SearchResult{}
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"query":   query,
		"type":    mediaType,
		"results": results,
	})
}

func browseHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	mediaType, err := normalizeBrowseType(r.URL.Query().Get("type"))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": err.Error(),
		})
		return
	}

	categoryID := strings.TrimSpace(r.URL.Query().Get("category"))
	if categoryID == "" {
		categories, err := FetchBrowseCategories(mediaType)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error": fmt.Sprintf("Failed to load categories: %v", err),
			})
			return
		}
		if categories == nil {
			categories = []BrowseCategory{}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"type":       mediaType,
			"categories": categories,
		})
		return
	}

	page := 1
	if rawPage := strings.TrimSpace(r.URL.Query().Get("page")); rawPage != "" {
		if parsed, parseErr := strconv.Atoi(rawPage); parseErr == nil && parsed > 0 {
			page = parsed
		}
	}

	limit := defaultBrowseLimit
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if parsed, parseErr := strconv.Atoi(rawLimit); parseErr == nil && parsed > 0 {
			if parsed > maxBrowseLimit {
				parsed = maxBrowseLimit
			}
			limit = parsed
		}
	}

	pageResult, err := FetchBrowseCategory(mediaType, categoryID, page, limit)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": fmt.Sprintf("Failed to load category: %v", err),
		})
		return
	}
	if pageResult.Results == nil {
		pageResult.Results = []SearchResult{}
	}

	json.NewEncoder(w).Encode(pageResult)
}

func processHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	input := r.FormValue("input")
	fmt.Printf("Processing request for input: %s\n", input)

	w.Header().Set("Content-Type", "application/json")

	// Check whether this input is a series/brand URL or PID (or a single episode)
	series, isSeries, pid, pidType, progMeta, err := TryFetchSeries(input)
	if err != nil {
		msg := fmt.Sprintf("Error resolving input: %v", err)
		if isSeries {
			msg = fmt.Sprintf("Error fetching series episodes: %v", err)
		} else if pid == "" {
			msg = fmt.Sprintf("Error resolving PID: %v", err)
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": msg,
		})
		return
	}

	if isSeries {
		if series == nil || len(series.Episodes) == 0 {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error": "No episodes found for series",
			})
			return
		}

		json.NewEncoder(w).Encode(map[string]interface{}{
			"is_series":             true,
			"series_title":          series.Title,
			"series_description":    series.Description,
			"series_image":          series.ImageURL,
			"series_channel":        series.Channel,
			"series_genre":          series.Genre,
			"series_base_url":       series.BaseURL,
			"series_slices":         series.Slices,
			"current_slice_id":      series.CurrentSliceID,
			"series_total_episodes": series.TotalEpisodes,
			"series_current_page":   series.CurrentPage,
			"series_has_more":       series.HasMore,
			"series_episodes":       series.Episodes,
		})
		return
	}

	streams, err := findStreamsWithInfo(pid, pidType, progMeta)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": fmt.Sprintf("Error searching for streams: %v", err),
		})
		return
	}

	if len(streams) == 0 {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": "No streams found",
		})
		return
	}

	// Because we sorted streams in FindStreams, the first one is the best.
	bestStream := &streams[0]
	mediaType := bestStream.MediaType
	if mediaType == "" {
		mediaType = "video"
	}

	// Prepare metadata
	metadata := map[string]interface{}{
		"pid":        pid,
		"url":        bestStream.URL,
		"audio_url":  bestStream.AudioURL,
		"quality":    bestStream.Resolution,
		"format":     bestStream.Format,
		"bitrate":    bestStream.Bitrate,
		"media_type": mediaType,
	}

	// Add programme metadata if available
	if bestStream.Metadata != nil {
		metadata["show_name"] = bestStream.Metadata.ShowName
		metadata["episode_title"] = bestStream.Metadata.EpisodeTitle
		metadata["series_num"] = bestStream.Metadata.SeriesNum
		metadata["episode_num"] = bestStream.Metadata.EpisodeNum
		metadata["channel"] = bestStream.Metadata.Channel
		metadata["genre"] = bestStream.Metadata.Genre
		if synopsis := strings.TrimSpace(bestStream.Metadata.LongSynopsis); synopsis != "" {
			metadata["synopsis"] = synopsis
		} else if synopsis := strings.TrimSpace(bestStream.Metadata.ShortSynopsis); synopsis != "" {
			metadata["synopsis"] = synopsis
		}
		if relDate := formatBBCDate(bestStream.Metadata.FirstBroadcast); relDate != "" {
			metadata["release_date"] = relDate
		}

		// Add thumbnail URL if available
		if bestStream.Metadata.ThumbnailPID != "" {
			metadata["thumbnail"] = fmt.Sprintf("https://ichef.bbci.co.uk/images/ic/640x360/%s.jpg", bestStream.Metadata.ThumbnailPID)
		}
	}

	json.NewEncoder(w).Encode(metadata)
}

func downloadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	videoURL := r.FormValue("url")
	audioURL := r.FormValue("audio_url")
	pid := r.FormValue("pid")
	quality := r.FormValue("quality")
	mediaType := r.FormValue("media_type")

	// Get metadata for this PID
	streams, err := FindStreams(pid)
	if err != nil || len(streams) == 0 {
		http.Error(w, "Failed to find stream metadata", http.StatusInternalServerError)
		return
	}

	bestStream := &streams[0]
	if bestStream.MediaType == "audio" {
		mediaType = "audio"
		if audioURL == "" {
			audioURL = bestStream.AudioURL
		}
		if quality == "" {
			quality = bestStream.Resolution
		}
	} else if mediaType == "" {
		mediaType = "video"
	}

	if err := GlobalDownloadManager.StartDownload(pid, videoURL, audioURL, bestStream.SubtitleURL, bestStream.Metadata, quality, mediaType); err != nil {
		http.Error(w, fmt.Sprintf("Failed to start download: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"success": true, "pid": "%s"}`, pid)
}

func cancelHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	pid := r.FormValue("pid")
	if pid == "" {
		http.Error(w, "PID required", http.StatusBadRequest)
		return
	}

	if err := GlobalDownloadManager.CancelDownload(pid); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"success": true}`)
}
