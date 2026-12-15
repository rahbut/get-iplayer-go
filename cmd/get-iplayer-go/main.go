package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

func main() {
	flag.Parse()

	args := flag.Args()
	if len(args) < 1 {
		fmt.Println("Usage: get-iplayer-go <PID or URL>")
		fmt.Println("       get-iplayer-go web")
		fmt.Println("")
		fmt.Println("  <PID or URL>: The episode PID or URL to download.")
		fmt.Println("  web: Start the web server interface.")
		fmt.Println("\nOptions:")
		flag.PrintDefaults()
		os.Exit(1)
	}

	input := args[0]

	// Check if user wants web mode
	if input == "web" {
		startWebServer()
		return
	}

	fmt.Printf("get-iplayer-go %s (%s)\n", Version, BuildTime)
	runCLI(input)
}

func runCLI(input string) {
	// Ensure downloads directory exists
	if err := ensureDownloadDir(); err != nil {
		log.Fatalf("Error creating downloads directory: %v", err)
	}

	pid, err := ResolvePID(input)
	if err != nil {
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
			"is_series":        true,
			"series_title":     series.Title,
			"series_base_url":  series.BaseURL,
			"series_slices":    series.Slices,
			"current_slice_id": series.CurrentSliceID,
			"series_episodes":  series.Episodes,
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
