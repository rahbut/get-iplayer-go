package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DownloadThumbnail downloads the programme thumbnail from BBC's image CDN
func DownloadThumbnail(thumbnailPID string, outputPath string) error {
	return DownloadThumbnailForMedia(thumbnailPID, outputPath, "video")
}

// DownloadThumbnailForMedia downloads the programme thumbnail from BBC's image CDN.
// For audio programmes, it prefers square 1200x1200 artwork before falling back to 16:9.
func DownloadThumbnailForMedia(thumbnailPID string, outputPath string, mediaType string) error {
	if thumbnailPID == "" {
		return fmt.Errorf("no thumbnail PID provided")
	}

	var urls []string
	if mediaType == "audio" {
		urls = []string{
			fmt.Sprintf("https://ichef.bbci.co.uk/images/ic/1200x1200/%s.jpg", thumbnailPID),
			fmt.Sprintf("https://ichef.bbci.co.uk/images/ic/1920x1080/%s.jpg", thumbnailPID),
			fmt.Sprintf("https://ichef.bbci.co.uk/images/ic/1280x720/%s.jpg", thumbnailPID),
		}
	} else {
		urls = []string{
			fmt.Sprintf("https://ichef.bbci.co.uk/images/ic/1920x1080/%s.jpg", thumbnailPID),
			fmt.Sprintf("https://ichef.bbci.co.uk/images/ic/1280x720/%s.jpg", thumbnailPID),
		}
	}

	var lastErr error
	for _, imgURL := range urls {
		resp, err := http.Get(imgURL)
		if err != nil {
			lastErr = err
			continue
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("thumbnail request failed with status: %d", resp.StatusCode)
			continue
		}

		// Success - write to file
		outFile, err := os.Create(outputPath)
		if err != nil {
			resp.Body.Close()
			return fmt.Errorf("failed to create thumbnail file: %v", err)
		}

		_, err = io.Copy(outFile, resp.Body)
		resp.Body.Close()
		closeErr := outFile.Close()
		if err != nil {
			return fmt.Errorf("failed to write thumbnail: %v", err)
		}
		if closeErr != nil {
			return fmt.Errorf("failed to close thumbnail file: %v", closeErr)
		}

		return nil
	}

	return fmt.Errorf("failed to download thumbnail: %v", lastErr)
}

func appendMetadataArg(args []string, key, value string) []string {
	if strings.TrimSpace(value) == "" {
		return args
	}
	return append(args, "-metadata", fmt.Sprintf("%s=%s", key, value))
}

func buildMetadataArgs(metadata *ProgrammeMetadata, year, lyrics, copyright string, hdVideo int) []string {
	var args []string

	args = appendMetadataArg(args, "title", metadata.EpisodeTitle)

	if metadata.Channel != "" {
		args = appendMetadataArg(args, "artist", metadata.Channel)
		args = appendMetadataArg(args, "album_artist", metadata.Channel)
		args = appendMetadataArg(args, "network", metadata.Channel)
	}

	if metadata.ShowName != "" {
		args = appendMetadataArg(args, "album", metadata.ShowName)
		args = appendMetadataArg(args, "show", metadata.ShowName)
		args = appendMetadataArg(args, "grouping", metadata.ShowName)
	}

	if metadata.SeriesNum > 0 {
		args = appendMetadataArg(args, "season_number", fmt.Sprintf("%d", metadata.SeriesNum))
		args = appendMetadataArg(args, "disc", fmt.Sprintf("%d", metadata.SeriesNum))
	}

	if metadata.EpisodeNum > 0 {
		args = appendMetadataArg(args, "episode_sort", fmt.Sprintf("%d", metadata.EpisodeNum))
		args = appendMetadataArg(args, "track", fmt.Sprintf("%d", metadata.EpisodeNum))
	}

	args = appendMetadataArg(args, "date", year)
	args = appendMetadataArg(args, "genre", metadata.Genre)

	if metadata.ShortSynopsis != "" {
		args = appendMetadataArg(args, "comment", metadata.ShortSynopsis)
		args = appendMetadataArg(args, "description", metadata.ShortSynopsis)
	}

	args = appendMetadataArg(args, "synopsis", lyrics)
	args = appendMetadataArg(args, "copyright", copyright)
	args = appendMetadataArg(args, "episode_id", metadata.PID)

	if hdVideo > 0 {
		args = appendMetadataArg(args, "hd_video", fmt.Sprintf("%d", hdVideo))
	}

	return args
}

func prepareTagMetadata(metadata *ProgrammeMetadata) (year, lyrics, copyright string) {
	// Build lyrics field (long description + links)
	lyrics = metadata.LongSynopsis
	if metadata.PlayerURL != "" {
		lyrics += fmt.Sprintf("\n\nPLAY: %s", metadata.PlayerURL)
	}
	if metadata.WebURL != "" {
		lyrics += fmt.Sprintf("\n\nINFO: %s", metadata.WebURL)
	}

	// Extract year from first broadcast date
	year = time.Now().Format("2006")
	if metadata.FirstBroadcast != "" {
		if len(metadata.FirstBroadcast) >= 4 {
			year = metadata.FirstBroadcast[:4]
		}
	}

	// Build copyright string
	copyright = fmt.Sprintf("%s BBC (programme data only)", year)
	return year, lyrics, copyright
}

// TagMediaFile dispatches metadata tagging to the appropriate handler for video (MP4) or audio (M4A).
func TagMediaFile(filename string, metadata *ProgrammeMetadata, quality, mediaType string) error {
	if mediaType == "audio" {
		return TagM4AFile(filename, metadata)
	}
	return TagMP4File(filename, metadata, quality)
}

// TagM4AFile adds iTunes-compatible metadata tags and optional square artwork to an M4A file.
func TagM4AFile(filename string, metadata *ProgrammeMetadata) error {
	if metadata == nil {
		return fmt.Errorf("no metadata provided")
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg is required for metadata tagging but was not found on PATH")
	}

	var thumbnailPath string
	if metadata.ThumbnailPID != "" {
		candidate := filepath.Join(os.TempDir(), fmt.Sprintf("bbc_thumb_%s.jpg", metadata.PID))
		if err := DownloadThumbnailForMedia(metadata.ThumbnailPID, candidate, "audio"); err != nil {
			fmt.Printf("  Warning: Could not download thumbnail: %v\n", err)
		} else {
			thumbnailPath = candidate
			defer os.Remove(thumbnailPath)
		}
	}

	return tagM4AFileWithArtwork(filename, metadata, thumbnailPath)
}

func tagM4AFileWithArtwork(filename string, metadata *ProgrammeMetadata, thumbnailPath string) error {
	if metadata == nil {
		return fmt.Errorf("no metadata provided")
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg is required for metadata tagging but was not found on PATH")
	}

	fmt.Printf("  Tagging M4A file: %s\n", filepath.Base(filename))

	hasArtwork := false
	var artworkSize int64
	if thumbnailPath != "" {
		if info, err := os.Stat(thumbnailPath); err == nil && info.Size() > 0 {
			hasArtwork = true
			artworkSize = info.Size()
		}
	}

	year, lyrics, copyright := prepareTagMetadata(metadata)

	fmt.Printf("  Metadata to write:\n")
	fmt.Printf("    Title: %s\n", metadata.EpisodeTitle)
	fmt.Printf("    Show: %s\n", metadata.ShowName)
	if metadata.SeriesNum > 0 || metadata.EpisodeNum > 0 {
		fmt.Printf("    Episode: S%02dE%02d\n", metadata.SeriesNum, metadata.EpisodeNum)
	}
	fmt.Printf("    Channel: %s\n", metadata.Channel)
	if hasArtwork {
		fmt.Printf("    Artwork: %d bytes\n", artworkSize)
	}

	tempFile := filename + ".tagged.m4a"

	args := []string{
		"-i", filename,
	}
	if hasArtwork {
		args = append(args, "-i", thumbnailPath)
	}

	args = append(args, "-map", "0:a")
	if hasArtwork {
		args = append(args, "-map", "1")
	}

	args = append(args, "-c", "copy")

	if hasArtwork {
		// Audio-only file has no video track, so embedded artwork is v:0
		args = append(args, "-disposition:v:0", "attached_pic")
	}

	args = append(args, buildMetadataArgs(metadata, year, lyrics, copyright, 0)...)
	// Explicitly specify -f mp4 for compatibility with minimal FFmpeg builds without the ipod muxer.
	args = append(args, "-movflags", "+faststart", "-f", "mp4", "-y", tempFile)

	cmd := exec.Command("ffmpeg", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		os.Remove(tempFile)
		return fmt.Errorf("ffmpeg tagging failed: %v\nOutput: %s", err, string(output))
	}

	if err := os.Remove(filename); err != nil {
		os.Remove(tempFile)
		return fmt.Errorf("failed to remove original file: %v", err)
	}
	if err := os.Rename(tempFile, filename); err != nil {
		return fmt.Errorf("failed to rename tagged file: %v", err)
	}

	fmt.Printf("  ✓ Metadata tags written successfully\n")
	return nil
}

// TagMP4File adds iTunes-compatible metadata tags to an MP4 file
func TagMP4File(filename string, metadata *ProgrammeMetadata, resolution string) error {
	if metadata == nil {
		return fmt.Errorf("no metadata provided")
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg is required for metadata tagging but was not found on PATH")
	}

	fmt.Printf("  Tagging MP4 file: %s\n", filepath.Base(filename))

	// Download thumbnail to temp file
	var thumbnailPath string
	var thumbnailData []byte
	if metadata.ThumbnailPID != "" {
		thumbnailPath = filepath.Join(os.TempDir(), fmt.Sprintf("bbc_thumb_%s.jpg", metadata.PID))
		err := DownloadThumbnail(metadata.ThumbnailPID, thumbnailPath)
		if err != nil {
			fmt.Printf("  Warning: Could not download thumbnail: %v\n", err)
		} else {
			// Read thumbnail data for embedding
			thumbnailData, err = os.ReadFile(thumbnailPath)
			if err != nil {
				fmt.Printf("  Warning: Could not read thumbnail: %v\n", err)
				thumbnailData = nil
			}
			// Schedule cleanup
			defer os.Remove(thumbnailPath)
		}
	}

	// Determine HD video flag
	hdVideo := 0
	if strings.Contains(resolution, "1920x1080") {
		hdVideo = 2 // 1080p
	} else if strings.Contains(resolution, "1280x720") {
		hdVideo = 1 // 720p
	}

	year, lyrics, copyright := prepareTagMetadata(metadata)

	// Print what we're about to tag
	fmt.Printf("  Metadata to write:\n")
	fmt.Printf("    Title: %s\n", metadata.EpisodeTitle)
	fmt.Printf("    Show: %s\n", metadata.ShowName)
	fmt.Printf("    Episode: S%02dE%02d\n", metadata.SeriesNum, metadata.EpisodeNum)
	fmt.Printf("    Channel: %s\n", metadata.Channel)
	fmt.Printf("    HD Flag: %d\n", hdVideo)
	if len(thumbnailData) > 0 {
		fmt.Printf("    Artwork: %d bytes\n", len(thumbnailData))
	}

	// Use ffmpeg to write metadata tags
	// Create temp output file
	tempFile := filename + ".tagged.mp4"

	// Build ffmpeg command with metadata
	args := []string{
		"-i", filename,
	}

	// Add artwork as second input if available
	if len(thumbnailData) > 0 && thumbnailPath != "" {
		args = append(args, "-i", thumbnailPath)
	}

	// Map streams
	args = append(args, "-map", "0") // Map all streams from main input
	if len(thumbnailData) > 0 && thumbnailPath != "" {
		args = append(args, "-map", "1") // Map artwork from second input
	}

	// Copy without re-encoding
	args = append(args, "-c", "copy")

	// Set artwork disposition if present
	if len(thumbnailData) > 0 && thumbnailPath != "" {
		args = append(args, "-disposition:v:1", "attached_pic")
	}

	// Add metadata tags (preserving stream-level metadata such as subtitle language)
	args = append(args, buildMetadataArgs(metadata, year, lyrics, copyright, hdVideo)...)

	// Output file
	args = append(args, "-y", tempFile)

	// Run ffmpeg
	cmd := exec.Command("ffmpeg", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg tagging failed: %v\nOutput: %s", err, string(output))
	}

	// FFmpeg's MP4 muxer re-sets the track_enabled (default) flag on subtitle
	// tracks during stream copy; clear it again so subtitles aren't auto-enabled.
	if err := clearSubtitleDefaultFlag(tempFile); err != nil {
		fmt.Printf("  Warning: Could not clear subtitle default flag: %v\n", err)
	}

	// Replace original file with tagged version
	if err := os.Remove(filename); err != nil {
		return fmt.Errorf("failed to remove original file: %v", err)
	}
	if err := os.Rename(tempFile, filename); err != nil {
		return fmt.Errorf("failed to rename tagged file: %v", err)
	}

	fmt.Printf("  ✓ Metadata tags written successfully\n")
	return nil
}
