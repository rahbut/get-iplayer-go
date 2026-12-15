package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// progressTracker manages concurrent progress display for audio and video
type progressTracker struct {
	mu            sync.Mutex
	audioProgress     string
	videoProgress     string
	started           bool
	audioExtraWorkers <-chan int
	videoExtraWorkers <-chan int
}

func newProgressTracker() *progressTracker {
	return &progressTracker{}
}

func (pt *progressTracker) updateAudio(percent float64, current, total int) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	bar := createProgressBar(percent, 40)
	pt.audioProgress = fmt.Sprintf("  [Audio] %s %5.1f%% (%d/%d segments)", bar, percent, current, total)
	pt.display()
}

func (pt *progressTracker) updateVideo(percent float64, current, total int) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	bar := createProgressBar(percent, 40)
	pt.videoProgress = fmt.Sprintf("  [Video] %s %5.1f%% (%d/%d segments)", bar, percent, current, total)
	pt.display()
}

// createProgressBar creates a visual progress bar
func createProgressBar(percent float64, width int) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}

	filled := int((percent / 100.0) * float64(width))
	if filled > width {
		filled = width
	}

	bar := "["
	for i := 0; i < width; i++ {
		if i < filled {
			bar += "="
		} else if i == filled && filled < width {
			bar += ">"
		} else {
			bar += " "
		}
	}
	bar += "]"

	return bar
}

func (pt *progressTracker) display() {
	if !pt.started {
		pt.started = true
		// Reserve two lines for progress
		fmt.Println()
		fmt.Println()
	}

	// Move cursor up 2 lines and redraw both progress bars
	fmt.Print("\033[2A") // Move up 2 lines
	fmt.Print("\033[K")  // Clear line
	if pt.audioProgress != "" {
		fmt.Println(pt.audioProgress)
	} else {
		fmt.Println("  [Audio] Starting...")
	}
	fmt.Print("\033[K") // Clear line
	if pt.videoProgress != "" {
		fmt.Println(pt.videoProgress)
	} else {
		fmt.Println("  [Video] Starting...")
	}
}

func (pt *progressTracker) finish() {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	// Just print a newline to move past the progress lines
	// The completion messages will be printed after this
}

// isMPDPath checks whether a local path or HTTP(S) URL points to an .mpd manifest,
// ignoring any query string or fragment parameters.
func isMPDPath(raw string) bool {
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		if u, err := url.Parse(raw); err == nil {
			return strings.HasSuffix(strings.ToLower(u.Path), ".mpd")
		}
	}
	return strings.HasSuffix(strings.ToLower(raw), ".mpd")
}

// downloadVideo downloads only the video stream to a .ts file
func downloadVideo(videoURL, tsFilename string, concurrentSegments int) error {
	// We only support MPD streams now - always use segment downloader
	if !isMPDPath(videoURL) {
		return fmt.Errorf("unsupported video URL format (expected .mpd): %s", videoURL)
	}

	fmt.Printf("  Using segment downloader for DASH video (concurrency: %d)\n", concurrentSegments)
	return downloadVideoSegments(videoURL, tsFilename, concurrentSegments)
}

// downloadVideoWithProgress downloads video with concurrent progress tracking
func downloadVideoWithProgress(videoURL, tsFilename string, concurrentSegments int, progress *progressTracker) error {
	if !isMPDPath(videoURL) {
		return fmt.Errorf("unsupported video URL format (expected .mpd): %s", videoURL)
	}
	return downloadVideoSegmentsWithProgress(videoURL, tsFilename, concurrentSegments, progress)
}

// downloadVideoSegments uses our custom segment downloader
func downloadVideoSegments(mpdPath, outputFile string, concurrentSegments int) error {
	userAgent := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36"

	var videoMedia *DASHMedia
	var err error

	// Check if it's a local file or HTTP URL
	if strings.HasPrefix(mpdPath, "http://") || strings.HasPrefix(mpdPath, "https://") {
		// HTTP URL - fetch and parse
		videoMedia, _, err = ParseMPD(mpdPath, userAgent)
	} else {
		// Local file - read and parse
		mpdContent, readErr := os.ReadFile(mpdPath)
		if readErr != nil {
			return fmt.Errorf("failed to read MPD: %v", readErr)
		}
		videoMedia, _, err = ParseMPDContent(string(mpdContent))
	}

	if err != nil {
		return fmt.Errorf("failed to parse MPD: %v", err)
	}

	if videoMedia == nil {
		return fmt.Errorf("no video media found in MPD")
	}

	// Create download config
	config := DownloadConfig{
		ConcurrentSegments: concurrentSegments,
		MaxRetries:         10,
		UserAgent:          userAgent,
	}

	// Download segments with progress
	return DownloadSegments(videoMedia.Segments, outputFile, "video", config, func(percent float64, current, total int) {
		fmt.Printf("\r  [Video] %.1f%% (%d/%d segments)   ", percent, current, total)
	})
}

// downloadVideoSegmentsWithProgress is like downloadVideoSegments but uses progress tracker
func downloadVideoSegmentsWithProgress(mpdPath, outputFile string, concurrentSegments int, progress *progressTracker) error {
	return downloadVideoSegmentsWithProgressAndContext(context.Background(), mpdPath, outputFile, concurrentSegments, progress)
}

// parseMPDForVideo parses an MPD file (local or HTTP) and returns video segments
func parseMPDForVideo(mpdPath string) ([]DASHSegment, error) {
	userAgent := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36"

	var videoMedia *DASHMedia
	var err error

	if strings.HasPrefix(mpdPath, "http://") || strings.HasPrefix(mpdPath, "https://") {
		videoMedia, _, err = ParseMPD(mpdPath, userAgent)
	} else {
		mpdContent, readErr := os.ReadFile(mpdPath)
		if readErr != nil {
			return nil, fmt.Errorf("failed to read MPD: %v", readErr)
		}
		videoMedia, _, err = ParseMPDContent(string(mpdContent))
	}

	if err != nil {
		return nil, fmt.Errorf("failed to parse MPD: %v", err)
	}

	if videoMedia == nil {
		return nil, fmt.Errorf("no video media found in MPD")
	}

	return videoMedia.Segments, nil
}

// downloadVideoSegmentsWithProgressAndContext downloads video with context support for cancellation
func downloadVideoSegmentsWithProgressAndContext(ctx context.Context, mpdPath, outputFile string, concurrentSegments int, progress *progressTracker) error {
	segments, err := parseMPDForVideo(mpdPath)
	if err != nil {
		return err
	}

	config := DownloadConfig{
		ConcurrentSegments: concurrentSegments,
		MaxRetries:         10,
		UserAgent:          "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36",
		ExtraWorkersChan:   progress.videoExtraWorkers,
	}

	return DownloadSegmentsWithContext(ctx, segments, outputFile, "video", config, func(percent float64, current, total int) {
		progress.updateVideo(percent, current, total)
	})
}

// downloadAudio downloads only the audio stream to a .m4a file
func downloadAudio(audioURL, videoURL, audioFilename string, concurrentSegments int) error {
	// If no separate audio URL, we try to extract audio from the video URL
	targetAudioURL := audioURL
	if targetAudioURL == "" {
		targetAudioURL = videoURL
	}

	// We only support MPD streams now - always use segment downloader
	if !isMPDPath(targetAudioURL) {
		return fmt.Errorf("unsupported audio URL format (expected .mpd): %s", targetAudioURL)
	}

	fmt.Printf("  Using segment downloader for DASH audio (concurrency: %d)\n", concurrentSegments)
	return downloadAudioSegments(targetAudioURL, audioFilename, concurrentSegments)
}

// downloadAudioWithProgress downloads audio with concurrent progress tracking
func downloadAudioWithProgress(audioURL, videoURL, audioFilename string, concurrentSegments int, progress *progressTracker) error {
	targetAudioURL := audioURL
	if targetAudioURL == "" {
		targetAudioURL = videoURL
	}

	if !isMPDPath(targetAudioURL) {
		return fmt.Errorf("unsupported audio URL format (expected .mpd): %s", targetAudioURL)
	}

	return downloadAudioSegmentsWithProgress(targetAudioURL, audioFilename, concurrentSegments, progress)
}

// downloadAudioSegments uses our custom segment downloader
func downloadAudioSegments(mpdPath, outputFile string, concurrentSegments int) error {
	userAgent := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36"

	var audioMedia *DASHMedia
	var err error

	// Check if it's a local file or HTTP URL
	if strings.HasPrefix(mpdPath, "http://") || strings.HasPrefix(mpdPath, "https://") {
		// HTTP URL - fetch and parse
		_, audioMedia, err = ParseMPD(mpdPath, userAgent)
	} else {
		// Local file - read and parse
		mpdContent, readErr := os.ReadFile(mpdPath)
		if readErr != nil {
			return fmt.Errorf("failed to read MPD: %v", readErr)
		}
		_, audioMedia, err = ParseMPDContent(string(mpdContent))
	}

	if err != nil {
		return fmt.Errorf("failed to parse MPD: %v", err)
	}

	if audioMedia == nil {
		return fmt.Errorf("no audio media found in MPD")
	}

	// Create download config
	config := DownloadConfig{
		ConcurrentSegments: concurrentSegments,
		MaxRetries:         10,
		UserAgent:          userAgent,
	}

	// Download segments with progress
	return DownloadSegments(audioMedia.Segments, outputFile, "audio", config, func(percent float64, current, total int) {
		fmt.Printf("\r  [Audio] %.1f%% (%d/%d segments)   ", percent, current, total)
	})
}

// downloadAudioSegmentsWithProgress is like downloadAudioSegments but uses progress tracker
func downloadAudioSegmentsWithProgress(mpdPath, outputFile string, concurrentSegments int, progress *progressTracker) error {
	return downloadAudioSegmentsWithProgressAndContext(context.Background(), mpdPath, outputFile, concurrentSegments, progress)
}

// parseMPDForAudio parses an MPD file (local or HTTP) and returns audio segments
func parseMPDForAudio(mpdPath string) ([]DASHSegment, error) {
	userAgent := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36"

	var audioMedia *DASHMedia
	var err error

	if strings.HasPrefix(mpdPath, "http://") || strings.HasPrefix(mpdPath, "https://") {
		_, audioMedia, err = ParseMPD(mpdPath, userAgent)
	} else {
		mpdContent, readErr := os.ReadFile(mpdPath)
		if readErr != nil {
			return nil, fmt.Errorf("failed to read MPD: %v", readErr)
		}
		_, audioMedia, err = ParseMPDContent(string(mpdContent))
	}

	if err != nil {
		return nil, fmt.Errorf("failed to parse MPD: %v", err)
	}

	if audioMedia == nil {
		return nil, fmt.Errorf("no audio media found in MPD")
	}

	return audioMedia.Segments, nil
}

// downloadAudioSegmentsWithProgressAndContext downloads audio with context support for cancellation
func downloadAudioSegmentsWithProgressAndContext(ctx context.Context, mpdPath, outputFile string, concurrentSegments int, progress *progressTracker) error {
	segments, err := parseMPDForAudio(mpdPath)
	if err != nil {
		return err
	}

	config := DownloadConfig{
		ConcurrentSegments: concurrentSegments,
		MaxRetries:         10,
		UserAgent:          "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36",
		ExtraWorkersChan:   progress.audioExtraWorkers,
	}

	return DownloadSegmentsWithContext(ctx, segments, outputFile, "audio", config, func(percent float64, current, total int) {
		progress.updateAudio(percent, current, total)
	})
}

// validateMediaFile checks that a media file exists, is non-empty, contains a valid
// stream of the expected mediaType ("audio" or "video"), and reports a positive duration via ffprobe.
func validateMediaFile(file, mediaType string) (time.Duration, error) {
	info, err := os.Stat(file)
	if err != nil {
		return 0, fmt.Errorf("%s file not found: %v", mediaType, err)
	}
	if info.Size() == 0 {
		return 0, fmt.Errorf("%s file is empty", mediaType)
	}

	streamSpec := "a:0"
	if mediaType == "video" {
		streamSpec = "v:0"
	}

	cmd := exec.Command("ffprobe",
		"-v", "error",
		"-select_streams", streamSpec,
		"-show_entries", "stream=codec_type:format=duration",
		"-of", "default=noprint_wrappers=1",
		file)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return 0, fmt.Errorf("ffprobe failed on %s: %v (%s)", mediaType, err, strings.TrimSpace(string(output)))
	}

	var hasStream bool
	var duration float64
	var hasDuration bool
	expectedCodecLine := "codec_type=" + mediaType
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == expectedCodecLine {
			hasStream = true
		} else if strings.HasPrefix(line, "duration=") {
			val := strings.TrimPrefix(line, "duration=")
			if val != "" && val != "N/A" {
				if parsed, parseErr := strconv.ParseFloat(val, 64); parseErr == nil {
					duration = parsed
					hasDuration = true
				}
			}
		}
	}

	if !hasStream {
		return 0, fmt.Errorf("no valid %s stream found in file", mediaType)
	}
	if !hasDuration || duration <= 0 {
		return 0, fmt.Errorf("%s file has invalid or zero duration", mediaType)
	}

	return time.Duration(duration * float64(time.Second)), nil
}

// validateAVDurationMatch ensures audio and video durations are reasonably consistent,
// catching truncated downloads without assuming any fixed programme length.
func validateAVDurationMatch(videoDur, audioDur time.Duration) error {
	diff := videoDur - audioDur
	if diff < 0 {
		diff = -diff
	}
	longer := videoDur
	if audioDur > longer {
		longer = audioDur
	}

	// Allow 10% tolerance or 5 seconds (whichever is larger) for container/segment rounding.
	tolerance := longer / 10
	if tolerance < 5*time.Second {
		tolerance = 5 * time.Second
	}

	if diff > tolerance {
		return fmt.Errorf("video (%v) and audio (%v) durations differ by more than %v",
			videoDur.Round(time.Second),
			audioDur.Round(time.Second),
			tolerance.Round(time.Second))
	}
	return nil
}

// validateAudioFile checks that an audio file exists, is non-empty, contains a valid
// audio stream, and reports a positive duration via ffprobe.
func validateAudioFile(file string) error {
	_, err := validateMediaFile(file, "audio")
	return err
}

// muxStreams combines video and audio (and optionally subtitles) into final MP4.
// If srtFilename is non-empty the SRT is embedded as a mov_text subtitle track.
func muxStreams(tsFilename, audioFilename, srtFilename, outputFilename string) error {
	args := []string{
		"-y", "-loglevel", "error",
		"-i", tsFilename,
		"-i", audioFilename,
	}

	if srtFilename != "" {
		args = append(args, "-i", srtFilename)
	}

	args = append(args, "-map", "0:v", "-c:v", "copy", "-map", "1:a", "-c:a", "copy")

	if srtFilename != "" {
		args = append(args, "-map", "2:s", "-c:s", "mov_text", "-metadata:s:s:0", "language=eng")
	}

	args = append(args, "-movflags", "+faststart", outputFilename)

	cmdMux := exec.Command("ffmpeg", args...)
	var stderrBuf bytes.Buffer
	cmdMux.Stderr = &stderrBuf

	fmt.Printf("  Remuxing file...\n")
	if err := cmdMux.Run(); err != nil {
		ffmpegErr := strings.TrimSpace(stderrBuf.String())
		if ffmpegErr != "" {
			return fmt.Errorf("mux failed: %v: %s", err, ffmpegErr)
		}
		return fmt.Errorf("mux failed: %v", err)
	}

	if srtFilename != "" {
		if err := clearSubtitleDefaultFlag(outputFilename); err != nil {
			fmt.Printf("  Warning: Could not clear subtitle default flag: %v\n", err)
		}
	}

	return nil
}

// remuxAudioToM4A remuxes concatenated DASH audio segments into a clean, faststart M4A container.
// Uses -f mp4 explicitly so it works with minimal FFmpeg builds that omit the ipod muxer.
func remuxAudioToM4A(inputPath, outputPath string) error {
	cmd := exec.Command("ffmpeg",
		"-y", "-loglevel", "error",
		"-i", inputPath,
		"-vn", "-c:a", "copy",
		"-movflags", "+faststart",
		"-f", "mp4",
		outputPath)

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Run(); err != nil {
		os.Remove(outputPath)
		ffmpegErr := strings.TrimSpace(stderrBuf.String())
		if ffmpegErr != "" {
			return fmt.Errorf("audio remux failed: %v: %s", err, ffmpegErr)
		}
		return fmt.Errorf("audio remux failed: %v", err)
	}

	return nil
}

// DownloadAudioStream downloads a DASH audio-only stream (e.g. BBC Sounds) in 2 steps:
// 1) Download DASH audio segments concurrently to a temp file
// 2) Validate with ffprobe and remux cleanly to an M4A container
func DownloadAudioStream(audioURL, outputFilename string, concurrentSegments int) error {
	if !isMPDPath(audioURL) {
		return fmt.Errorf("unsupported audio URL format (expected .mpd): %s", audioURL)
	}

	tempAudioPath := outputFilename + ".tmp.m4a"
	defer os.Remove(tempAudioPath)

	fmt.Println("\nStep 1/2: Downloading Audio...")
	if err := downloadAudioSegments(audioURL, tempAudioPath, concurrentSegments); err != nil {
		return fmt.Errorf("audio download failed: %v", err)
	}
	fmt.Println("\n  [Audio] Download Complete!")

	fmt.Println("\nStep 2/2: Validating and finalizing M4A...")
	if err := validateAudioFile(tempAudioPath); err != nil {
		return fmt.Errorf("audio validation failed: %v", err)
	}
	fmt.Println("  ✓ Audio validated")

	if err := remuxAudioToM4A(tempAudioPath, outputFilename); err != nil {
		return err
	}
	fmt.Println("  ✓ M4A finalized!")

	return nil
}

// DownloadStream downloads video and audio (and subtitles if available), then muxes them.
func DownloadStream(videoURL, audioURL, subtitleURL, outputFilename string, concurrentSegments int) error {
	return downloadSequential(videoURL, audioURL, subtitleURL, outputFilename, concurrentSegments)
}

// downloadSequential downloads audio, video, and subtitles concurrently, then muxes everything.
func downloadSequential(videoURL, audioURL, subtitleURL, outputFilename string, concurrentSegments int) error {
	tsFilename := outputFilename + ".ts"
	audioFilename := outputFilename + ".m4a"
	srtTempFilename := strings.TrimSuffix(outputFilename, ".mp4") + ".srt"

	// Download Audio, Video, and Subtitles concurrently
	fmt.Println("\nStep 1/3: Downloading Audio and Video concurrently...")
	if audioURL == "" {
		fmt.Println("  (No separate audio URL provided, will extract from video URL)")
	}

	// Create progress tracker for concurrent display
	progress := newProgressTracker()

	// Create signal channels for bidirectional thread scaling
	audioToVideo := make(chan int, 1)
	videoToAudio := make(chan int, 1)

	// Cross-wire the signals so each listens to the other
	progress.audioExtraWorkers = videoToAudio
	progress.videoExtraWorkers = audioToVideo

	// Channel to collect errors from goroutines
	type downloadResult struct {
		name string
		err  error
	}
	// Buffer for audio, video, and subtitles
	results := make(chan downloadResult, 3)

	// Download audio in goroutine
	go func() {
		err := downloadAudioWithProgress(audioURL, videoURL, audioFilename, concurrentSegments, progress)
		// Signal to Video that Audio has finished and released its thread quota
		select {
		case audioToVideo <- concurrentSegments:
		default:
		}
		if err != nil {
			os.Remove(audioFilename) // Clean up partial file
		}
		results <- downloadResult{name: "audio", err: err}
	}()

	// Download video in goroutine
	go func() {
		err := downloadVideoWithProgress(videoURL, tsFilename, concurrentSegments, progress)
		// Signal to Audio that Video has finished and released its thread quota
		select {
		case videoToAudio <- concurrentSegments:
		default:
		}
		if err != nil {
			os.Remove(tsFilename) // Clean up partial file
		}
		results <- downloadResult{name: "video", err: err}
	}()

	// Download and convert subtitles concurrently — non-blocking on the critical path
	if subtitleURL != "" {
		go func() {
			err := DownloadAndConvertSubtitles(subtitleURL, srtTempFilename)
			results <- downloadResult{name: "subtitles", err: err}
		}()
	}

	// Wait for audio and video (and subtitles if requested)
	var audioErr, videoErr, subtitleErr error
	expected := 2
	if subtitleURL != "" {
		expected = 3
	}
	for i := 0; i < expected; i++ {
		result := <-results
		switch result.name {
		case "audio":
			audioErr = result.err
		case "video":
			videoErr = result.err
		case "subtitles":
			subtitleErr = result.err
		}
	}

	// Finish progress display and show completion
	progress.finish()
	if audioErr == nil {
		fmt.Println("  [Audio] Download Complete!")
	}
	if videoErr == nil {
		fmt.Println("  [Video] Download Complete!")
	}
	if subtitleURL != "" {
		if subtitleErr == nil {
			fmt.Println("  [Subs]  Download Complete!")
		} else {
			fmt.Printf("  [Subs]  Warning: %v\n", subtitleErr)
		}
	}

	// Check for fatal errors (subtitles failure is non-fatal)
	if audioErr != nil {
		os.Remove(audioFilename)
		os.Remove(tsFilename)
		os.Remove(srtTempFilename)
		return fmt.Errorf("audio download failed: %v", audioErr)
	}
	if videoErr != nil {
		os.Remove(audioFilename)
		os.Remove(tsFilename)
		os.Remove(srtTempFilename)
		return fmt.Errorf("video download failed: %v", videoErr)
	}

	// Step 2: Validate both files
	fmt.Println("\nStep 2/3: Validating downloads...")

	// Validate audio
	audioDur, err := validateMediaFile(audioFilename, "audio")
	if err != nil {
		os.Remove(audioFilename)
		os.Remove(tsFilename)
		os.Remove(srtTempFilename)
		return fmt.Errorf("audio validation failed: %v", err)
	}
	fmt.Println("  ✓ Audio validated")

	// Validate video
	videoDur, err := validateMediaFile(tsFilename, "video")
	if err != nil {
		os.Remove(tsFilename)
		os.Remove(audioFilename)
		os.Remove(srtTempFilename)
		return fmt.Errorf("video validation failed: %v", err)
	}

	if err := validateAVDurationMatch(videoDur, audioDur); err != nil {
		os.Remove(tsFilename)
		os.Remove(audioFilename)
		os.Remove(srtTempFilename)
		return fmt.Errorf("duration consistency validation failed: %v", err)
	}
	fmt.Println("  ✓ Video validated")

	// Step 3: Mux — embed subtitles in the same pass if the SRT is ready
	fmt.Println("\nStep 3/3: Muxing to MP4...")

	// Determine whether we have a usable SRT to embed
	srtFilename := ""
	if subtitleURL != "" && subtitleErr == nil {
		srtFilename = srtTempFilename
	}

	if err := muxStreams(tsFilename, audioFilename, srtFilename, outputFilename); err != nil {
		os.Remove(srtTempFilename)
		return err
	}

	// Cleanup temp files after successful mux
	os.Remove(tsFilename)
	os.Remove(audioFilename)
	os.Remove(srtTempFilename)

	fmt.Println("  ✓ Mux complete!")

	if srtFilename != "" {
		fmt.Println("  ✓ Subtitles embedded")
	}

	return nil
}
