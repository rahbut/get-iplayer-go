package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildMetadataArgs(t *testing.T) {
	metadata := &ProgrammeMetadata{
		PID:           "m0012345",
		EpisodeTitle:  "Episode Title",
		ShowName:      "Show Name",
		SeriesNum:     4,
		EpisodeNum:    7,
		ShortSynopsis: "Short synopsis",
		Genre:         "Drama",
		Channel:       "BBC One",
	}

	args := buildMetadataArgs(metadata, "2026", "Long synopsis", "2026 BBC (programme data only)", 2)
	joined := strings.Join(args, " ")

	expected := []string{
		"title=Episode Title",
		"artist=BBC One",
		"album_artist=BBC One",
		"network=BBC One",
		"album=Show Name",
		"show=Show Name",
		"grouping=Show Name",
		"season_number=4",
		"disc=4",
		"episode_sort=7",
		"track=7",
		"date=2026",
		"genre=Drama",
		"comment=Short synopsis",
		"description=Short synopsis",
		"synopsis=Long synopsis",
		"copyright=2026 BBC (programme data only)",
		"episode_id=m0012345",
		"hd_video=2",
	}

	for _, snippet := range expected {
		if !strings.Contains(joined, snippet) {
			t.Errorf("expected metadata args to contain %q, got %q", snippet, joined)
		}
	}
}

func TestBuildMetadataArgsOmitsEmptyValues(t *testing.T) {
	metadata := &ProgrammeMetadata{
		PID: "m0012345",
	}

	args := buildMetadataArgs(metadata, "2026", "", "", 0)
	joined := strings.Join(args, " ")

	for _, forbidden := range []string{"title=", "artist=", "album=", "season_number=", "disc=", "track=", "hd_video="} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("expected empty field %q to be omitted, got %q", forbidden, joined)
		}
	}
	if !strings.Contains(joined, "episode_id=m0012345") {
		t.Errorf("expected episode_id to be included, got %q", joined)
	}
}

func TestTagMP4FileWritesMetadataAndPreservesSubtitles(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}

	dir := t.TempDir()
	videoPath := filepath.Join(dir, "video.ts")
	audioPath := filepath.Join(dir, "audio.m4a")
	srtPath := filepath.Join(dir, "subs.srt")
	outPath := filepath.Join(dir, "out.mp4")

	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "color=c=black:s=160x90:d=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", videoPath).CombinedOutput(); err != nil {
		t.Fatalf("generate video: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "1",
		"-c:a", "aac", audioPath).CombinedOutput(); err != nil {
		t.Fatalf("generate audio: %v (%s)", err, string(out))
	}
	if err := os.WriteFile(srtPath, []byte("1\n00:00:00,000 --> 00:00:00,900\nHello world\n"), 0644); err != nil {
		t.Fatalf("write srt: %v", err)
	}

	if err := muxStreams(videoPath, audioPath, srtPath, outPath); err != nil {
		t.Fatalf("muxStreams failed: %v", err)
	}

	meta := &ProgrammeMetadata{
		PID:            "m0012345",
		ShowName:       "Death in Paradise",
		EpisodeTitle:   "Episode 1",
		SeriesNum:      15,
		EpisodeNum:     1,
		Channel:        "BBC One",
		Genre:          "Drama",
		ShortSynopsis:  "Short synopsis",
		LongSynopsis:   "Long synopsis",
		FirstBroadcast: "2026-01-30T21:00:00Z",
	}

	if err := TagMP4File(outPath, meta, "1920x1080"); err != nil {
		t.Fatalf("TagMP4File failed: %v", err)
	}

	// Probe format tags
	probeOut, err := exec.Command("ffprobe", "-v", "error",
		"-show_entries", "format_tags",
		"-of", "json", outPath).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe format_tags failed: %v (%s)", err, string(probeOut))
	}

	var parsed struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(probeOut, &parsed); err != nil {
		t.Fatalf("unmarshal ffprobe output: %v", err)
	}

	expectedTags := map[string]string{
		"title":         "Episode 1",
		"artist":        "BBC One",
		"album_artist":  "BBC One",
		"network":       "BBC One",
		"album":         "Death in Paradise",
		"show":          "Death in Paradise",
		"grouping":      "Death in Paradise",
		"season_number": "15",
		"disc":          "15",
		"episode_sort":  "1",
		"track":         "1",
		"episode_id":    "m0012345",
		"date":          "2026",
		"genre":         "Drama",
		"hd_video":      "2",
	}
	for k, want := range expectedTags {
		if got := parsed.Format.Tags[k]; got != want {
			t.Errorf("tag %q = %q, want %q", k, got, want)
		}
	}

	// Verify subtitle stream language and default=0 disposition survived tagging
	subOut, err := exec.Command("ffprobe", "-v", "error",
		"-select_streams", "s:0",
		"-show_entries", "stream_disposition=default:stream_tags=language",
		"-of", "compact=p=0", outPath).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe subtitle stream failed: %v (%s)", err, string(subOut))
	}
	subLine := strings.TrimSpace(string(subOut))
	if !strings.Contains(subLine, "disposition:default=0") {
		t.Errorf("subtitle default disposition not cleared: %s", subLine)
	}
	if !strings.Contains(subLine, "tag:language=eng") {
		t.Errorf("subtitle language=eng was lost during tagging: %s", subLine)
	}
}
