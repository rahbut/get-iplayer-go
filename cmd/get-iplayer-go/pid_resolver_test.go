package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResolvePID(t *testing.T) {
	tests := []struct {
		input    string
		expected string
		hasError bool
	}{
		{"m0012345", "m0012345", false},
		{"https://www.bbc.co.uk/iplayer/episode/m0012345/show-name", "m0012345", false},
		{"http://bbc.co.uk/programmes/b006q2x0", "b006q2x0", false},
		{"https://www.bbc.co.uk/programmes/b016mw91/episodes/player", "b016mw91", false},
		{"invalid", "", true},
		{"http://google.com/", "", true},
		{"https://www.bbc.co.uk/iplayer/episode/m0012345", "m0012345", false},
	}

	for _, tc := range tests {
		pid, err := ResolvePID(tc.input)
		if tc.hasError {
			if err == nil {
				t.Errorf("Expected error for input %s, got nil", tc.input)
			}
		} else {
			if err != nil {
				t.Errorf("Unexpected error for input %s: %v", tc.input, err)
			}
			if pid != tc.expected {
				t.Errorf("For input %s, expected %s, got %s", tc.input, tc.expected, pid)
			}
		}
	}
}

func TestIsSeriesURL(t *testing.T) {
	tests := []struct {
		input    string
		expected bool
	}{
		{"https://www.bbc.co.uk/iplayer/episodes/b01pvmf6", true},
		{"https://www.bbc.co.uk/iplayer/episodes/b01pvmf6/death-in-paradise?seriesId=b01pvmf6-structural-2-b01pvmm2", true},
		{"https://www.bbc.co.uk/iplayer/episode/m0012345", false},
		{"https://www.bbc.co.uk/programmes/b016mw91", false},
		{"b01pvmf6", false},
	}

	for _, tc := range tests {
		if got := IsSeriesURL(tc.input); got != tc.expected {
			t.Errorf("IsSeriesURL(%q) = %v, expected %v", tc.input, got, tc.expected)
		}
	}
}

func TestSeriesURLCandidates(t *testing.T) {
	brandCandidates := seriesURLCandidates("b01pvmf6", "brand")
	if len(brandCandidates) != 2 ||
		brandCandidates[0] != "https://www.bbc.co.uk/iplayer/episodes/b01pvmf6" ||
		brandCandidates[1] != "https://www.bbc.co.uk/programmes/b01pvmf6/episodes/player?page=1" {
		t.Fatalf("unexpected brand candidates: %v", brandCandidates)
	}

	seriesCandidates := seriesURLCandidates("b016mw91", "series")
	if len(seriesCandidates) != 2 ||
		seriesCandidates[0] != "https://www.bbc.co.uk/programmes/b016mw91/episodes/player?page=1" ||
		seriesCandidates[1] != "https://www.bbc.co.uk/iplayer/episodes/b016mw91" {
		t.Fatalf("unexpected series candidates: %v", seriesCandidates)
	}
}

func TestExtractSeriesResultFromState(t *testing.T) {
	rawState := `{
		"header": {
			"title": "Death in Paradise",
			"currentSliceId": "b01pvmf6-structural-2-b01pvmm2",
			"availableSlices": [
				{"id": "b01pvmf6-structural-1-b016mw91", "title": "Series 1"},
				{"id": "b01pvmf6-structural-2-b01pvmm2", "title": "Series 2"},
				{"id": "trailers", "title": "Trailers"},
				{"id": "clips", "title": "Clips"},
				{"id": "extras", "title": "Extras"},
				{"id": "more-like-this", "title": "More Like This"}
			]
		},
		"entities": {
			"results": [
				{
					"episode": {
						"id": "b01pvn3m",
						"title": {"default": "Death in Paradise"},
						"subtitle": {"default": "Series 2: Episode 1"},
						"synopsis": {"small": "A plantation owner is murdered."},
						"image": {"default": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123456.jpg"}
					}
				}
			]
		}
	}`

	var state map[string]interface{}
	if err := json.Unmarshal([]byte(rawState), &state); err != nil {
		t.Fatalf("unmarshal test state: %v", err)
	}

	res, err := extractSeriesResultFromState(state, "https://www.bbc.co.uk/iplayer/episodes/b01pvmf6/death-in-paradise?seriesId=b01pvmf6-structural-2-b01pvmm2")
	if err != nil {
		t.Fatalf("extractSeriesResultFromState failed: %v", err)
	}

	if res.Title != "Death in Paradise" {
		t.Errorf("Title = %q, want %q", res.Title, "Death in Paradise")
	}
	if res.BaseURL != "https://www.bbc.co.uk/iplayer/episodes/b01pvmf6/death-in-paradise" {
		t.Errorf("BaseURL = %q, want query stripped", res.BaseURL)
	}
	if res.CurrentSliceID != "b01pvmf6-structural-2-b01pvmm2" {
		t.Errorf("CurrentSliceID = %q", res.CurrentSliceID)
	}
	if len(res.Slices) != 2 {
		t.Fatalf("expected 2 filtered episode slices, got %d (%+v)", len(res.Slices), res.Slices)
	}
	if res.Slices[0].Title != "Series 1" || res.Slices[1].Title != "Series 2" {
		t.Errorf("unexpected slices: %+v", res.Slices)
	}
	if len(res.Episodes) != 1 {
		t.Fatalf("expected 1 episode, got %d", len(res.Episodes))
	}
	ep := res.Episodes[0]
	if ep.ID != "b01pvn3m" || ep.Subtitle != "Series 2: Episode 1" || ep.ImageURL != "https://ichef.bbci.co.uk/images/ic/640x360/p0123456.jpg" {
		t.Errorf("unexpected episode: %+v", ep)
	}
}

func TestExtractSchemaSeriesEpisodes(t *testing.T) {
	html := `<html><head>
		<script type="application/ld+json">{"@type":"BreadcrumbList","itemListElement":[]}</script>
		<script type="application/ld+json">{
			"@type": "TVSeason",
			"name": "Series 1",
			"episode": [
				{
					"@type": "TVEpisode",
					"identifier": "b018h2dr",
					"name": "Episode 8",
					"episodeNumber": 8,
					"description": "Season finale.",
					"image": "https://ichef.bbci.co.uk/images/ic/480xn/p07td8bt.jpg"
				},
				{
					"@type": "TVEpisode",
					"identifier": "m0033gy6",
					"name": "Christmas Special 2026",
					"episodeNumber": 19,
					"description": "Festive mystery.",
					"image": "https://ichef.bbci.co.uk/images/ic/480xn/p0pm8jmp.jpg"
				}
			]
		}</script>
	</head></html>`

	res, err := extractSchemaSeriesEpisodes(html)
	if err != nil {
		t.Fatalf("extractSchemaSeriesEpisodes failed: %v", err)
	}
	if res.Title != "Series 1" {
		t.Errorf("Title = %q, want %q", res.Title, "Series 1")
	}
	if len(res.Episodes) != 2 {
		t.Fatalf("expected 2 episodes, got %d", len(res.Episodes))
	}
	// When episode name is already "Episode 8", subtitle should use seriesName rather than repeating "Episode 8"
	if res.Episodes[0].ID != "b018h2dr" || res.Episodes[0].Title != "Episode 8" || res.Episodes[0].Subtitle != "Series 1" {
		t.Errorf("unexpected episode 0: %+v", res.Episodes[0])
	}
	if res.Episodes[1].ID != "m0033gy6" || res.Episodes[1].Title != "Christmas Special 2026" || res.Episodes[1].Subtitle != "Episode 19" {
		t.Errorf("unexpected episode 1: %+v", res.Episodes[1])
	}
}

func TestExtractNextPageURL(t *testing.T) {
	base := "https://www.bbc.co.uk/programmes/b01pvmf6/episodes/player?page=1"
	tests := []struct {
		name string
		html string
		want string
	}{
		{
			name: "link rel next",
			html: `<link rel="next" href="?page=2">`,
			want: "https://www.bbc.co.uk/programmes/b01pvmf6/episodes/player?page=2",
		},
		{
			name: "anchor href before rel",
			html: `<a class="btn" href="?page=2&amp;foo=1" rel="next">Next</a>`,
			want: "https://www.bbc.co.uk/programmes/b01pvmf6/episodes/player?page=2&foo=1",
		},
		{
			name: "no next link",
			html: `<a href="?page=1" rel="prev">Prev</a>`,
			want: "",
		},
		{
			name: "self link ignored",
			html: `<link rel="next" href="?page=1">`,
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractNextPageURL(tc.html, base); got != tc.want {
				t.Errorf("extractNextPageURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFetchSeriesResultJSONLDPagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch page {
		case "", "1":
			fmt.Fprint(w, `<html>
				<link rel="next" href="?page=2">
				<script type="application/ld+json">{
					"@type": "TVSeries",
					"name": "Test Show",
					"episode": [
						{"identifier": "m0000001", "name": "Ep 1"},
						{"identifier": "m0000002", "name": "Ep 2"}
					]
				}</script>
			</html>`)
		case "2":
			fmt.Fprint(w, `<html>
				<script type="application/ld+json">{
					"@type": "TVSeries",
					"name": "Test Show",
					"episode": [
						{"identifier": "m0000002", "name": "Ep 2 Duplicate"},
						{"identifier": "m0000003", "name": "Ep 3"}
					]
				}</script>
			</html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res, err := FetchSeriesResult(srv.URL + "/episodes/player?page=1")
	if err != nil {
		t.Fatalf("FetchSeriesResult failed: %v", err)
	}
	if res.Title != "Test Show" {
		t.Errorf("Title = %q, want %q", res.Title, "Test Show")
	}
	if len(res.Episodes) != 3 {
		t.Fatalf("expected 3 deduplicated episodes across 2 pages, got %d: %+v", len(res.Episodes), res.Episodes)
	}
	wantIDs := []string{"m0000001", "m0000002", "m0000003"}
	for i, want := range wantIDs {
		if res.Episodes[i].ID != want {
			t.Errorf("episode[%d].ID = %q, want %q", i, res.Episodes[i].ID, want)
		}
	}
}

func TestGenerateFilename(t *testing.T) {
	tests := []struct {
		name     string
		pid      string
		metadata *ProgrammeMetadata
		want     string
	}{
		{
			name:     "nil metadata falls back to PID",
			pid:      "m0012345",
			metadata: nil,
			want:     "m0012345.mp4",
		},
		{
			name: "standard episodic TV",
			pid:  "b016mw99",
			metadata: &ProgrammeMetadata{
				ShowName:     "Death in Paradise",
				EpisodeTitle: "Episode 1",
				SeriesNum:    15,
				EpisodeNum:   1,
			},
			want: "Death.in.Paradise.S15E01.mp4",
		},
		{
			name: "special without series number includes episode title",
			pid:  "m0033gy6",
			metadata: &ProgrammeMetadata{
				ShowName:     "Death in Paradise",
				EpisodeTitle: "Christmas Special 2026",
				SeriesNum:    0,
				EpisodeNum:   19,
			},
			want: "Death.in.Paradise.Christmas.Special.2026.mp4",
		},
		{
			name: "film where show name equals episode title avoids duplication",
			pid:  "m0099999",
			metadata: &ProgrammeMetadata{
				ShowName:     "Paddington",
				EpisodeTitle: "paddington",
			},
			want: "Paddington.mp4",
		},
		{
			name: "show name only",
			pid:  "m0099998",
			metadata: &ProgrammeMetadata{
				ShowName: "Planet Earth: Special",
			},
			want: "Planet.Earth.Special.mp4",
		},
		{
			name: "episode title only",
			pid:  "m0099997",
			metadata: &ProgrammeMetadata{
				EpisodeTitle: "One-Off Documentary / Part 1?",
			},
			want: "One-Off.Documentary.Part.1.mp4",
		},
		{
			name: "empty metadata fields fall back to PID",
			pid:  "m0099996",
			metadata: &ProgrammeMetadata{
				ShowName:     "   ",
				EpisodeTitle: "///",
			},
			want: "m0099996.mp4",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := generateFilename(tc.pid, tc.metadata); got != tc.want {
				t.Errorf("generateFilename() = %q, want %q", got, tc.want)
			}
		})
	}
}
