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
		{"http://bbc.co.uk/programmes/b0123456", "b0123456", false},
		{"https://www.bbc.co.uk/programmes/p0123456/episodes/player", "p0123456", false},
		{"https://www.bbc.co.uk/sounds/play/p0123456", "p0123456", false},
		{"https://www.bbc.co.uk/sounds/brand/b0123456", "b0123456", false},
		{"https://www.bbc.co.uk/sounds/series/m0012345", "m0012345", false},
		{"https://www.bbc.co.uk/sounds/play/live:bbc_radio_fourfm", "", true},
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
		{"https://www.bbc.co.uk/iplayer/episodes/b0123456", true},
		{"https://www.bbc.co.uk/iplayer/episodes/b0123456/example-show?seriesId=b0123456-structural-2-p0000002", true},
		{"https://www.bbc.co.uk/sounds/brand/b0123456", true},
		{"https://www.bbc.co.uk/sounds/series/m0012345", true},
		{"https://www.bbc.co.uk/sounds/play/p0123456", false},
		{"https://www.bbc.co.uk/iplayer/episode/m0012345", false},
		{"https://www.bbc.co.uk/programmes/p0123456", false},
		{"b0123456", false},
	}

	for _, tc := range tests {
		if got := IsSeriesURL(tc.input); got != tc.expected {
			t.Errorf("IsSeriesURL(%q) = %v, expected %v", tc.input, got, tc.expected)
		}
	}
}

func TestSeriesURLCandidates(t *testing.T) {
	brandCandidates := seriesURLCandidates("b0123456", "brand", false)
	if len(brandCandidates) != 3 ||
		brandCandidates[0] != "https://www.bbc.co.uk/iplayer/episodes/b0123456" ||
		brandCandidates[1] != "https://www.bbc.co.uk/programmes/b0123456/episodes/player?page=1" ||
		brandCandidates[2] != "https://www.bbc.co.uk/sounds/brand/b0123456" {
		t.Fatalf("unexpected TV brand candidates: %v", brandCandidates)
	}

	seriesCandidates := seriesURLCandidates("p0123456", "series", false)
	if len(seriesCandidates) != 3 ||
		seriesCandidates[0] != "https://www.bbc.co.uk/programmes/p0123456/episodes/player?page=1" ||
		seriesCandidates[1] != "https://www.bbc.co.uk/iplayer/episodes/p0123456" ||
		seriesCandidates[2] != "https://www.bbc.co.uk/sounds/series/p0123456" {
		t.Fatalf("unexpected TV series candidates: %v", seriesCandidates)
	}

	audioBrandCandidates := seriesURLCandidates("b0123456", "brand", true)
	if len(audioBrandCandidates) != 2 ||
		audioBrandCandidates[0] != "https://www.bbc.co.uk/sounds/brand/b0123456" ||
		audioBrandCandidates[1] != "https://www.bbc.co.uk/programmes/b0123456/episodes/player?page=1" {
		t.Fatalf("unexpected audio brand candidates: %v", audioBrandCandidates)
	}

	audioSeriesCandidates := seriesURLCandidates("m0012345", "series", true)
	if len(audioSeriesCandidates) != 2 ||
		audioSeriesCandidates[0] != "https://www.bbc.co.uk/sounds/series/m0012345" ||
		audioSeriesCandidates[1] != "https://www.bbc.co.uk/programmes/m0012345/episodes/player?page=1" {
		t.Fatalf("unexpected audio series candidates: %v", audioSeriesCandidates)
	}
}

func TestExtractSeriesResultFromState(t *testing.T) {
	rawState := `{
		"header": {
			"title": "Example Show",
			"currentSliceId": "b0123456-structural-2-p0000002",
			"availableSlices": [
				{"id": "b0123456-structural-1-p0000001", "title": "Series 1"},
				{"id": "b0123456-structural-2-p0000002", "title": "Series 2"},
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
						"id": "m0012346",
						"title": {"default": "Example Show"},
						"subtitle": {"default": "Series 2: Episode 1"},
						"synopsis": {"small": "An example episode synopsis."},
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

	res, err := extractSeriesResultFromState(state, "https://www.bbc.co.uk/iplayer/episodes/b0123456/example-show?seriesId=b0123456-structural-2-p0000002")
	if err != nil {
		t.Fatalf("extractSeriesResultFromState failed: %v", err)
	}

	if res.Title != "Example Show" {
		t.Errorf("Title = %q, want %q", res.Title, "Example Show")
	}
	if res.BaseURL != "https://www.bbc.co.uk/iplayer/episodes/b0123456/example-show" {
		t.Errorf("BaseURL = %q, want query stripped", res.BaseURL)
	}
	if res.CurrentSliceID != "b0123456-structural-2-p0000002" {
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
	if ep.ID != "m0012346" || ep.Subtitle != "Series 2: Episode 1" || ep.ImageURL != "https://ichef.bbci.co.uk/images/ic/640x360/p0123456.jpg" {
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
					"identifier": "m0012347",
					"name": "Episode 8",
					"episodeNumber": 8,
					"description": "Season finale.",
					"image": "https://ichef.bbci.co.uk/images/ic/480xn/p0123457.jpg"
				},
				{
					"@type": "TVEpisode",
					"identifier": "m0012348",
					"name": "Festive Special",
					"episodeNumber": 19,
					"description": "Special episode.",
					"image": "https://ichef.bbci.co.uk/images/ic/480xn/p0123458.jpg"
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
	if res.Episodes[0].ID != "m0012347" || res.Episodes[0].Title != "Episode 8" || res.Episodes[0].Subtitle != "Series 1" {
		t.Errorf("unexpected episode 0: %+v", res.Episodes[0])
	}
	if res.Episodes[1].ID != "m0012348" || res.Episodes[1].Title != "Festive Special" || res.Episodes[1].Subtitle != "Episode 19" {
		t.Errorf("unexpected episode 1: %+v", res.Episodes[1])
	}
}

func TestExtractNextPageURL(t *testing.T) {
	base := "https://www.bbc.co.uk/programmes/b0123456/episodes/player?page=1"
	tests := []struct {
		name string
		html string
		want string
	}{
		{
			name: "link rel next",
			html: `<link rel="next" href="?page=2">`,
			want: "https://www.bbc.co.uk/programmes/b0123456/episodes/player?page=2",
		},
		{
			name: "anchor href before rel",
			html: `<a class="btn" href="?page=2&amp;foo=1" rel="next">Next</a>`,
			want: "https://www.bbc.co.uk/programmes/b0123456/episodes/player?page=2&foo=1",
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
			pid:  "m0012346",
			metadata: &ProgrammeMetadata{
				ShowName:     "Example Show",
				EpisodeTitle: "Episode 1",
				SeriesNum:    15,
				EpisodeNum:   1,
			},
			want: "Example.Show.S15E01.mp4",
		},
		{
			name: "special without series number includes episode title",
			pid:  "m0012348",
			metadata: &ProgrammeMetadata{
				ShowName:     "Example Show",
				EpisodeTitle: "Festive Special 2026",
				SeriesNum:    0,
				EpisodeNum:   19,
			},
			want: "Example.Show.Festive.Special.2026.mp4",
		},
		{
			name: "film where show name equals episode title avoids duplication",
			pid:  "m0099999",
			metadata: &ProgrammeMetadata{
				ShowName:     "Example Film",
				EpisodeTitle: "example film",
			},
			want: "Example.Film.mp4",
		},
		{
			name: "show name only",
			pid:  "m0099998",
			metadata: &ProgrammeMetadata{
				ShowName: "Example Series: Special",
			},
			want: "Example.Series.Special.mp4",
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

func TestGenerateFilenameForAudio(t *testing.T) {
	tests := []struct {
		name     string
		pid      string
		metadata *ProgrammeMetadata
		want     string
	}{
		{
			name:     "nil metadata falls back to PID.m4a",
			pid:      "p0123456",
			metadata: nil,
			want:     "p0123456.m4a",
		},
		{
			name: "radio show without series numbers uses show + episode title",
			pid:  "p0123456",
			metadata: &ProgrammeMetadata{
				ShowName:     "Example Radio Show",
				EpisodeTitle: "Archive: Example Topic",
			},
			want: "Example.Radio.Show.Archive.Example.Topic.m4a",
		},
		{
			name: "radio drama with series and episode numbers",
			pid:  "m0020001",
			metadata: &ProgrammeMetadata{
				ShowName:     "Radio Drama",
				EpisodeTitle: "Episode 2",
				SeriesNum:    3,
				EpisodeNum:   2,
			},
			want: "Radio.Drama.S03E02.m4a",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := generateFilenameForMedia(tc.pid, tc.metadata, "audio"); got != tc.want {
				t.Errorf("generateFilenameForMedia() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFetchSeriesResultSoundsNextDataPagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch page {
		case "", "1":
			fmt.Fprint(w, `<html><script id="__NEXT_DATA__" type="application/json">{
				"props": {"pageProps": {"dehydratedState": {"queries": [{
					"state": {"data": {"data": [
						{
							"id": "container",
							"title": "Example Radio Show",
							"description": "Daily example podcast.",
							"data": {
								"image_url": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123499.jpg",
								"network": {"short_title": "Radio 4"}
							}
						},
						{"id": "container_list",
						 "uris": {"pagination": {"offset": 0, "limit": 2, "total": 3}},
						 "data": [
							{
								"type": "playable_item",
								"id": "vpid0001",
								"urn": "urn:bbc:radio:episode:p0123456",
								"titles": {"primary": "Example Radio Show", "secondary": "Example Topic 1", "entity_title": "Example Topic 1"},
								"synopses": {"short": "First example synopsis."},
								"image_url": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123450.jpg",
								"release": {"label": "15 Dec 2026"},
								"duration": {"label": "40 mins"}
							},
							{
								"type": "playable_item",
								"id": "vpid0002",
								"urn": "urn:bbc:radio:episode:p0123457",
								"titles": {"primary": "Example Radio Show", "secondary": "Example Topic 2", "entity_title": "Example Topic 2"},
								"synopses": {"short": "Second example synopsis."},
								"image_url": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123451.jpg"
							}
						]}
					]}}
				}]}}}
			}</script></html>`)
		case "2":
			fmt.Fprint(w, `<html><script id="__NEXT_DATA__" type="application/json">{
				"props": {"pageProps": {"dehydratedState": {"queries": [{
					"state": {"data": {"data": [
						{"id": "container", "title": "Example Radio Show"},
						{"id": "container_list",
						 "uris": {"pagination": {"offset": 2, "limit": 2, "total": 3}},
						 "data": [
							{
								"type": "playable_item",
								"id": "vpid0002",
								"urn": "urn:bbc:radio:episode:p0123457",
								"titles": {"primary": "Example Radio Show", "secondary": "Example Topic 2", "entity_title": "Example Topic 2"},
								"synopses": {"short": "Duplicate"},
								"image_url": ""
							},
							{
								"type": "playable_item",
								"id": "vpid0003",
								"urn": "urn:bbc:radio:episode:m0012349",
								"titles": {"primary": "Example Radio Show", "secondary": "Example Topic 3", "entity_title": "Example Topic 3"},
								"synopses": {"short": "Third example synopsis."},
								"image_url": ""
							}
						]}
					]}}
				}]}}}
			}</script></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res, err := FetchSeriesResult(srv.URL + "/sounds/brand/b0123456")
	if err != nil {
		t.Fatalf("FetchSeriesResult failed: %v", err)
	}
	if res.Title != "Example Radio Show" {
		t.Errorf("Title = %q, want %q", res.Title, "Example Radio Show")
	}
	if len(res.Episodes) != 3 {
		t.Fatalf("expected 3 deduplicated episodes across 2 pages, got %d: %+v", len(res.Episodes), res.Episodes)
	}
	wantIDs := []string{"p0123456", "p0123457", "m0012349"}
	for i, want := range wantIDs {
		if res.Episodes[i].ID != want {
			t.Errorf("episode[%d].ID = %q, want %q (must come from urn, not vpid)", i, res.Episodes[i].ID, want)
		}
	}
	if res.Description != "Daily example podcast." || res.Channel != "Radio 4" || res.ImageURL != "https://ichef.bbci.co.uk/images/ic/480x480/p0123499.jpg" {
		t.Errorf("unexpected Sounds branding: desc=%q channel=%q img=%q", res.Description, res.Channel, res.ImageURL)
	}
	if res.Episodes[0].ReleaseDate != "15 Dec 2026" || res.Episodes[0].Duration != "40 mins" {
		t.Errorf("unexpected Sounds episode date/duration: %+v", res.Episodes[0])
	}
	if res.Episodes[0].ImageURL != "https://ichef.bbci.co.uk/images/ic/640x360/p0123450.jpg" {
		t.Errorf("episode[0].ImageURL = %q", res.Episodes[0].ImageURL)
	}
}

func TestEnrichIPlayerEpisodeDatesAndBranding(t *testing.T) {
	iblServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ibl/v1/episodes/m0012346,m0012347" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"episodes": [
					{
						"id": "m0012346",
						"release_date_time": "2024-04-22T00:00:00.000Z",
						"versions": [{"hd": true, "first_broadcast": "22 Apr 2024", "duration": {"text": "59 mins"}}]
					},
					{
						"id": "m0012347",
						"release_date_time": "1999-12-30T00:00:00.000Z",
						"versions": [{"hd": false, "first_broadcast": "30 Dec 1999", "duration": {"text": "30 mins"}}]
					}
				]
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer iblServer.Close()

	origIBL := iblAPIBaseURL
	iblAPIBaseURL = iblServer.URL
	defer func() { iblAPIBaseURL = origIBL }()

	rawState := `{
		"header": {
			"title": "Example Show",
			"subtitle": "Overall description of the example show.",
			"genre": "Science & Nature",
			"imageTemplate": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123459.jpg",
			"currentSliceId": "b0123456-structural-1-p0000001"
		},
		"pagination": {
			"currentPage": 1,
			"totalEpisodes": 100,
			"totalPages": 3,
			"perPage": 36
		},
		"entities": {
			"results": [
				{
					"episode": {
						"id": "m0012346",
						"title": {"default": "Example Show"},
						"subtitle": {"default": "Series 1: Episode 1"},
						"versions": [{"duration": {"text": "59 mins"}}]
					}
				},
				{
					"episode": {
						"id": "m0012347",
						"title": {"default": "Example Show"},
						"subtitle": {"default": "Archive Episode"},
						"versions": [{"duration": {"text": "30 mins"}}]
					}
				}
			]
		}
	}`
	var state map[string]interface{}
	if err := json.Unmarshal([]byte(rawState), &state); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	res, err := extractSeriesResultFromState(state, "https://www.bbc.co.uk/iplayer/episodes/b0123456")
	if err != nil {
		t.Fatalf("extractSeriesResultFromState: %v", err)
	}
	enrichIPlayerEpisodeDates(iblServer.Client(), res)

	if res.Description != "Overall description of the example show." || res.Genre != "Science & Nature" || res.ImageURL != "https://ichef.bbci.co.uk/images/ic/640x360/p0123459.jpg" {
		t.Errorf("unexpected iPlayer branding: %+v", res)
	}
	if res.Episodes[0].ReleaseDate != "22 Apr 2024" || res.Episodes[0].Duration != "59 mins" || res.Episodes[0].Quality != "HD" {
		t.Errorf("unexpected enriched HD episode: %+v", res.Episodes[0])
	}
	if res.Episodes[1].ReleaseDate != "30 Dec 1999" || res.Episodes[1].Duration != "30 mins" || res.Episodes[1].Quality != "SD" {
		t.Errorf("unexpected enriched SD episode: %+v", res.Episodes[1])
	}
	if res.CurrentPage != 1 || res.TotalEpisodes != 100 || !res.HasMore {
		t.Errorf("unexpected pagination metadata: page=%d total=%d hasMore=%v", res.CurrentPage, res.TotalEpisodes, res.HasMore)
	}
}

func TestLatestStructuralSliceID(t *testing.T) {
	tests := []struct {
		name   string
		slices []SeriesSlice
		want   string
	}{
		{
			name:   "empty slices",
			slices: nil,
			want:   "",
		},
		{
			name: "single slice",
			slices: []SeriesSlice{
				{ID: "unsliced", Title: "Episodes"},
			},
			want: "",
		},
		{
			name: "structural slices return latest",
			slices: []SeriesSlice{
				{ID: "b0123456-structural-1-p0000001", Title: "Series 1"},
				{ID: "b0123456-structural-2-p0000002", Title: "Series 2"},
				{ID: "b0123456-structural-3-p0000003", Title: "Series 3"},
			},
			want: "b0123456-structural-3-p0000003",
		},
		{
			name: "manual slices preserve BBC default order",
			slices: []SeriesSlice{
				{ID: "b0123456-manual-1-series_24", Title: "Series 24"},
				{ID: "b0123456-manual-2-extras", Title: "Extras"},
				{ID: "b0123456-manual-3-series_23", Title: "Series 23"},
			},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := latestStructuralSliceID(tc.slices); got != tc.want {
				t.Errorf("latestStructuralSliceID() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFetchSeriesResultDefaultsToLatestStructuralSeason(t *testing.T) {
	makeReduxHTML := func(currentSliceID, epID, epSubtitle string, slicesJSON string) string {
		return fmt.Sprintf(`<html><script>window.__IPLAYER_REDUX_STATE__ = {
			"header": {
				"title": "Example Show",
				"currentSliceId": %q,
				"availableSlices": %s
			},
			"entities": {
				"results": [{
					"episode": {
						"id": %q,
						"title": {"default": "Example Show"},
						"subtitle": {"default": %q},
						"release_date_time": "2026-11-12T00:00:00Z"
					}
				}]
			}
		};</script></html>`, currentSliceID, slicesJSON, epID, epSubtitle)
	}

	structuralSlices := `[
		{"id": "b0123456-structural-1-p0000001", "title": "Series 1"},
		{"id": "b0123456-structural-2-p0000002", "title": "Series 2"},
		{"id": "b0123456-structural-3-p0000003", "title": "Series 3"}
	]`
	manualSlices := `[
		{"id": "b0999999-manual-1-series_24", "title": "Series 24"},
		{"id": "b0999999-manual-2-series_23", "title": "Series 23"}
	]`

	iblServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"episodes":[]}`))
	}))
	defer iblServer.Close()
	origIBL := iblAPIBaseURL
	iblAPIBaseURL = iblServer.URL
	defer func() { iblAPIBaseURL = origIBL }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/iplayer/episodes/b0123456":
			switch r.URL.Query().Get("seriesId") {
			case "", "b0123456-structural-1-p0000001":
				fmt.Fprint(w, makeReduxHTML("b0123456-structural-1-p0000001", "m0000001", "Series 1: Episode 1", structuralSlices))
			case "b0123456-structural-3-p0000003":
				fmt.Fprint(w, makeReduxHTML("b0123456-structural-3-p0000003", "m0000003", "Series 3: Episode 1", structuralSlices))
			default:
				http.NotFound(w, r)
			}
		case "/iplayer/episodes/b0999999":
			fmt.Fprint(w, makeReduxHTML("b0999999-manual-1-series_24", "m0000024", "Series 24: Episode 1", manualSlices))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Bare brand URL with structural slices should automatically load the latest season (Series 3).
	res, err := FetchSeriesResult(srv.URL + "/iplayer/episodes/b0123456")
	if err != nil {
		t.Fatalf("FetchSeriesResult(bare) failed: %v", err)
	}
	if res.CurrentSliceID != "b0123456-structural-3-p0000003" {
		t.Errorf("CurrentSliceID = %q, want latest Series 3 slice", res.CurrentSliceID)
	}
	if len(res.Episodes) != 1 || res.Episodes[0].ID != "m0000003" {
		t.Errorf("unexpected episodes for latest season: %+v", res.Episodes)
	}

	// 2. Explicit ?seriesId=... should be respected (user chose Series 1).
	resExplicit, err := FetchSeriesResult(srv.URL + "/iplayer/episodes/b0123456?seriesId=b0123456-structural-1-p0000001")
	if err != nil {
		t.Fatalf("FetchSeriesResult(explicit) failed: %v", err)
	}
	if resExplicit.CurrentSliceID != "b0123456-structural-1-p0000001" || resExplicit.Episodes[0].ID != "m0000001" {
		t.Errorf("explicit seriesId was not preserved: slice=%q eps=%+v", resExplicit.CurrentSliceID, resExplicit.Episodes)
	}

	// 3. Manual slices should keep BBC's default (Series 24 first).
	resManual, err := FetchSeriesResult(srv.URL + "/iplayer/episodes/b0999999")
	if err != nil {
		t.Fatalf("FetchSeriesResult(manual) failed: %v", err)
	}
	if resManual.CurrentSliceID != "b0999999-manual-1-series_24" || resManual.Episodes[0].ID != "m0000024" {
		t.Errorf("manual slice default was not preserved: slice=%q eps=%+v", resManual.CurrentSliceID, resManual.Episodes)
	}
}
