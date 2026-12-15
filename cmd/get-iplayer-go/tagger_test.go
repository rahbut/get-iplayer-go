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
		ShowName:       "Example Show",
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
		"album":         "Example Show",
		"show":          "Example Show",
		"grouping":      "Example Show",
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

func TestAudioValidationRemuxAndTagM4A(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}

	dir := t.TempDir()
	rawAudio := filepath.Join(dir, "raw.m4a")
	outPath := filepath.Join(dir, "final.m4a")
	artPath := filepath.Join(dir, "cover.jpg")

	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "1",
		"-c:a", "aac", "-f", "mp4", rawAudio).CombinedOutput(); err != nil {
		t.Fatalf("generate audio: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "color=c=blue:s=200x200:d=1",
		"-frames:v", "1", artPath).CombinedOutput(); err != nil {
		t.Fatalf("generate artwork: %v (%s)", err, string(out))
	}

	if err := validateAudioFile(rawAudio); err != nil {
		t.Fatalf("validateAudioFile failed: %v", err)
	}

	if err := remuxAudioToM4A(rawAudio, outPath); err != nil {
		t.Fatalf("remuxAudioToM4A failed: %v", err)
	}

	meta := &ProgrammeMetadata{
		PID:            "p0123456",
		ShowName:       "Example Radio Show",
		EpisodeTitle:   "Example Topic",
		Channel:        "BBC Radio 4",
		Genre:          "Discussion & Talk",
		ShortSynopsis:  "Short radio synopsis",
		LongSynopsis:   "Long radio synopsis",
		FirstBroadcast: "2026-12-14T09:00:00Z",
		PlayerURL:      "https://www.bbc.co.uk/sounds/play/p0123456",
		WebURL:         "https://www.bbc.co.uk/programmes/p0123456",
	}

	if err := tagM4AFileWithArtwork(outPath, meta, artPath); err != nil {
		t.Fatalf("tagM4AFileWithArtwork failed: %v", err)
	}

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
		"title":        "Example Topic",
		"artist":       "BBC Radio 4",
		"album_artist": "BBC Radio 4",
		"network":      "BBC Radio 4",
		"album":        "Example Radio Show",
		"show":         "Example Radio Show",
		"grouping":     "Example Radio Show",
		"episode_id":   "p0123456",
		"date":         "2026",
		"genre":        "Discussion & Talk",
	}
	for k, want := range expectedTags {
		if got := parsed.Format.Tags[k]; got != want {
			t.Errorf("tag %q = %q, want %q", k, got, want)
		}
	}
	if _, exists := parsed.Format.Tags["hd_video"]; exists {
		t.Errorf("expected hd_video tag to be omitted for M4A, got %q", parsed.Format.Tags["hd_video"])
	}
	if !strings.Contains(parsed.Format.Tags["synopsis"], "PLAY: https://www.bbc.co.uk/sounds/play/p0123456") {
		t.Errorf("expected synopsis to contain BBC Sounds PlayerURL, got %q", parsed.Format.Tags["synopsis"])
	}

	// Verify artwork is embedded at v:0 with attached_pic=1
	artOut, err := exec.Command("ffprobe", "-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name:stream_disposition=attached_pic",
		"-of", "compact=p=0", outPath).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe artwork stream failed: %v (%s)", err, string(artOut))
	}
	artLine := strings.TrimSpace(string(artOut))
	if !strings.Contains(artLine, "disposition:attached_pic=1") {
		t.Errorf("expected v:0 attached_pic=1 on M4A, got %q", artLine)
	}
}
