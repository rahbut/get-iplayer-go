package main

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSortStreamsNumericResolution(t *testing.T) {
	streams := []StreamInfo{
		{Format: "dash", Resolution: "704x396", Bitrate: 1600},
		{Format: "dash", Resolution: "960x540", Bitrate: 2800},
		{Format: "hls", Resolution: "1920x1080", Bitrate: 9000},
		{Format: "dash", Resolution: "1280x720", Bitrate: 5390},
		{Format: "dash", Resolution: "1920x1080", Bitrate: 8810},
	}

	sortStreams(streams)

	want := []string{"1920x1080", "1280x720", "960x540", "704x396", "1920x1080"}
	for i, w := range want {
		if streams[i].Resolution != w {
			t.Errorf("streams[%d].Resolution = %q (format=%s), want %q", i, streams[i].Resolution, streams[i].Format, w)
		}
	}
	if streams[0].Format != "dash" || streams[len(streams)-1].Format != "hls" {
		t.Errorf("expected DASH streams before HLS, got first=%s last=%s", streams[0].Format, streams[len(streams)-1].Format)
	}
}

func TestSelectAudioOnlyStream(t *testing.T) {
	t.Run("prefers highest bitrate DASH and ignores HLS", func(t *testing.T) {
		candidates := []audioStreamCandidate{
			{URL: "https://cdn.example/high.m3u8", Bitrate: 320, Format: "hls", Priority: 10},
			{URL: "https://cdn.example/med.mpd?auth=1", Bitrate: 128, Format: "dash", Priority: 20},
			{URL: "http://cdn.example/high.mpd?auth=1", Bitrate: 320, Format: "dash", Priority: 20},
			{URL: "https://cdn.example/high-cf.mpd?auth=1", Bitrate: 320, Format: "dash", Priority: 40},
			{URL: "https://cdn.example/high-ak.mpd?auth=1", Bitrate: 320, Format: "dash", Priority: 20},
		}

		stream, ok := selectAudioOnlyStream(candidates)
		if !ok {
			t.Fatal("expected DASH audio stream to be selected")
		}
		if stream.MediaType != "audio" {
			t.Errorf("MediaType = %q, want %q", stream.MediaType, "audio")
		}
		if stream.Resolution != "Audio Only" {
			t.Errorf("Resolution = %q, want %q", stream.Resolution, "Audio Only")
		}
		if stream.Format != "dash" {
			t.Errorf("Format = %q, want %q", stream.Format, "dash")
		}
		if stream.Bitrate != 320 {
			t.Errorf("Bitrate = %d, want 320", stream.Bitrate)
		}
		if stream.AudioURL != "https://cdn.example/high-ak.mpd?auth=1" {
			t.Errorf("AudioURL = %q, want highest-priority HTTPS DASH URL", stream.AudioURL)
		}
		if stream.URL != "" || stream.SubtitleURL != "" {
			t.Errorf("expected empty video URL and subtitle URL, got URL=%q SubtitleURL=%q", stream.URL, stream.SubtitleURL)
		}
	})

	t.Run("rejects HLS-only candidates", func(t *testing.T) {
		candidates := []audioStreamCandidate{
			{URL: "https://cdn.example/audio.m3u8", Bitrate: 320, Format: "hls", Priority: 10},
		}
		if _, ok := selectAudioOnlyStream(candidates); ok {
			t.Fatal("expected HLS-only candidates not to match DASH audio selection")
		}
	})
}

func TestParseMPDSelectsHighestBandwidthAudioAdaptationSet(t *testing.T) {
	mpd := `<?xml version="1.0" encoding="utf-8"?>
<MPD mediaPresentationDuration="PT1M0.0S">
  <Period id="1">
    <BaseURL>https://cdn.example/audio.ism/dash/</BaseURL>
    <AdaptationSet contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.5">
      <SegmentTemplate timescale="24000" duration="153600"
        initialization="show-$RepresentationID$.dash"
        media="show-$RepresentationID$-$Number$.m4s"/>
      <Representation id="audio_eng_1=48000" bandwidth="48000"/>
      <Representation id="audio_eng_1=96000" bandwidth="96000"/>
    </AdaptationSet>
    <AdaptationSet contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2">
      <SegmentTemplate timescale="48000" duration="307200"
        initialization="show-$RepresentationID$.dash"
        media="show-$RepresentationID$-$Number$.m4s"/>
      <Representation id="audio_eng=128000" bandwidth="128000"/>
      <Representation id="audio_eng=320000" bandwidth="320000"/>
    </AdaptationSet>
  </Period>
</MPD>`

	videoMedia, audioMedia, err := ParseMPDContent(mpd)
	if err != nil {
		t.Fatalf("ParseMPDContent failed: %v", err)
	}
	if videoMedia != nil {
		t.Errorf("expected nil videoMedia for audio-only MPD, got %+v", videoMedia)
	}
	if audioMedia == nil {
		t.Fatal("expected non-nil audioMedia")
	}
	if audioMedia.RepresentationID != "audio_eng=320000" || audioMedia.Bandwidth != 320000 {
		t.Errorf("got rep=%q bandwidth=%d, want audio_eng=320000 / 320000", audioMedia.RepresentationID, audioMedia.Bandwidth)
	}
}

func TestIsMPDPath(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"/tmp/bbc_video_fhd_123.mpd", true},
		{"https://aod-dash-uk-live.akamaized.net/path/master.mpd?__gda__=12345_abc", true},
		{"https://aod-hls-uk-live.akamaized.net/path/master.m3u8?__gda__=12345_abc", false},
		{"http://example.com/manifest.MPD#frag", true},
		{"/tmp/audio.m4a", false},
	}

	for _, tc := range tests {
		if got := isMPDPath(tc.input); got != tc.want {
			t.Errorf("isMPDPath(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestValidateAVDurationMatch(t *testing.T) {
	tests := []struct {
		name     string
		videoDur time.Duration
		audioDur time.Duration
		wantErr  bool
	}{
		{"matching short clip", 10 * time.Second, 12 * time.Second, false},
		{"matching 30m show", 29*time.Minute + 58*time.Second, 30 * time.Minute, false},
		{"matching 2h film", 120 * time.Minute, 119 * time.Minute, false},
		{"truncated audio on 30m show", 30 * time.Minute, 15 * time.Minute, true},
		{"truncated video on 10m clip", 4 * time.Minute, 10 * time.Minute, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAVDurationMatch(tc.videoDur, tc.audioDur)
			if tc.wantErr && err == nil {
				t.Errorf("expected error for video=%v audio=%v, got nil", tc.videoDur, tc.audioDur)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error for video=%v audio=%v: %v", tc.videoDur, tc.audioDur, err)
			}
		})
	}
}

func TestValidateMediaFileShortClips(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}

	dir := t.TempDir()
	videoPath := filepath.Join(dir, "clip.ts")
	audioPath := filepath.Join(dir, "clip.m4a")

	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "color=c=black:s=160x90:d=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", videoPath).CombinedOutput(); err != nil {
		t.Fatalf("generate video: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-t", "2",
		"-c:a", "aac", "-f", "mp4", audioPath).CombinedOutput(); err != nil {
		t.Fatalf("generate audio: %v (%s)", err, string(out))
	}

	vDur, err := validateMediaFile(videoPath, "video")
	if err != nil {
		t.Fatalf("validateMediaFile(video) failed on 2s clip: %v", err)
	}
	aDur, err := validateMediaFile(audioPath, "audio")
	if err != nil {
		t.Fatalf("validateMediaFile(audio) failed on 2s clip: %v", err)
	}
	if err := validateAVDurationMatch(vDur, aDur); err != nil {
		t.Fatalf("validateAVDurationMatch failed on matching 2s clips: %v", err)
	}

	// Wrong media type should fail
	if _, err := validateMediaFile(audioPath, "video"); err == nil {
		t.Errorf("expected audio-only file to fail video validation")
	}
}
