package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeSearchType(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "all", false},
		{"all", "all", false},
		{"TV", "tv", false},
		{"iplayer", "tv", false},
		{"radio", "radio", false},
		{"sounds", "radio", false},
		{"audio", "radio", false},
		{"podcasts", "", true},
	}

	for _, tc := range tests {
		got, err := normalizeSearchType(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("normalizeSearchType(%q) expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("normalizeSearchType(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("normalizeSearchType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseIPlayerSearchResponse(t *testing.T) {
	raw := `{
		"new_search": {
			"query": "example show",
			"results": [
				{
					"id": "p0123456",
					"live": false,
					"type": "programme",
					"title": "Example Show",
					"count": 10,
					"status": "available",
					"images": {"standard": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123456.jpg"},
					"synopses": {"small": "An example documentary series."},
					"labels": {"category": "Nature"},
					"master_brand": {"titles": {"medium": "BBC One"}},
					"initial_children": [{"id": "m0012345", "title": "Example Show"}]
				},
				{
					"id": "m0012346",
					"live": false,
					"type": "programme",
					"title": "One-Off Special",
					"count": 1,
					"status": "available",
					"images": {"promotional": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0654321.jpg"},
					"synopses": {"medium": "A single special episode."},
					"master_brand": {"titles": {"large": "BBC Two"}},
					"initial_children": [{"id": "m0012347", "editorial_subtitle": "Special Edition"}]
				},
				{
					"id": "p0999998",
					"live": true,
					"type": "programme",
					"title": "Live Stream Channel",
					"count": 1,
					"status": "available"
				},
				{
					"id": "p0999999",
					"live": false,
					"type": "programme",
					"title": "Expired Show",
					"count": 2,
					"status": "unavailable"
				}
			]
		}
	}`

	results, err := parseIPlayerSearchResponse([]byte(raw))
	if err != nil {
		t.Fatalf("parseIPlayerSearchResponse error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results (live and unavailable filtered), got %d: %+v", len(results), results)
	}

	show := results[0]
	if show.PID != "p0123456" || show.Kind != "show" || show.MediaType != "tv" || show.EpisodeCount != 10 {
		t.Errorf("unexpected show result: %+v", show)
	}
	if show.Channel != "BBC One" || show.Category != "Nature" {
		t.Errorf("unexpected show channel/category: %+v", show)
	}
	if show.ImageURL != "https://ichef.bbci.co.uk/images/ic/640x360/p0123456.jpg" {
		t.Errorf("unexpected image URL: %q", show.ImageURL)
	}

	single := results[1]
	if single.PID != "m0012347" || single.Kind != "episode" || single.Subtitle != "Special Edition" {
		t.Errorf("expected single-episode programme to resolve to child episode PID, got: %+v", single)
	}
}

func TestParseSoundsSearchResponse(t *testing.T) {
	raw := `{
		"data": [
			{
				"id": "container_search",
				"data": [
					{
						"type": "container_item",
						"id": "b0123456",
						"urn": "urn:bbc:radio:brand:b0123456",
						"image_url": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123457.jpg",
						"titles": {"primary": "Example Radio Show"},
						"synopses": {"short": "An example radio drama."},
						"network": {"short_title": "Radio 4"},
						"playable_count": 42
					}
				]
			},
			{
				"id": "playable_search",
				"data": [
					{
						"type": "playable_item",
						"id": "m0012348",
						"urn": "urn:bbc:radio:episode:m0012349",
						"image_url": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0111111.jpg",
						"titles": {"primary": "Example Radio Omnibus", "entity_title": "Episode 2"},
						"synopses": {"short": "Weekend omnibus."},
						"network": {"short_title": "Radio 4"}
					},
					{
						"type": "playable_item",
						"id": "bbc_radio_fourfm",
						"urn": "urn:bbc:radio:live:bbc_radio_fourfm",
						"titles": {"primary": "Radio 4 Live"}
					}
				]
			},
			{
				"id": "music_categories",
				"data": [
					{
						"type": "container_item",
						"id": "b0999999",
						"titles": {"primary": "Fallback Category Should Be Ignored"}
					}
				]
			}
		]
	}`

	results, err := parseSoundsSearchResponse([]byte(raw))
	if err != nil {
		t.Fatalf("parseSoundsSearchResponse error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 Sounds results, got %d: %+v", len(results), results)
	}

	if results[0].PID != "b0123456" || results[0].Kind != "show" || results[0].MediaType != "radio" || results[0].Channel != "Radio 4" {
		t.Errorf("unexpected Sounds show result: %+v", results[0])
	}
	if results[0].ImageURL != "https://ichef.bbci.co.uk/images/ic/480x480/p0123457.jpg" {
		t.Errorf("unexpected Sounds image URL: %q", results[0].ImageURL)
	}

	if results[1].PID != "m0012349" || results[1].Kind != "episode" || results[1].Subtitle != "Episode 2" {
		t.Errorf("expected Sounds episode PID from URN (not VPID m0012348), got: %+v", results[1])
	}
}

func TestParsePopularTVResponse(t *testing.T) {
	raw := `{
		"group_episodes": {
			"count": 3,
			"elements": [
				{
					"id": "m0012350",
					"tleo_id": "p0123458",
					"live": false,
					"status": "available",
					"title": "Example Drama",
					"subtitle": "Series 1: Episode 1",
					"images": {"standard": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0222222.jpg"},
					"synopses": {"small": "An example drama series."}
				},
				{
					"id": "m0012351",
					"tleo_id": "p0123458",
					"live": false,
					"status": "available",
					"title": "Example Drama",
					"subtitle": "Series 1: Episode 2"
				},
				{
					"id": "m0012352",
					"tleo_id": "m0012352",
					"live": false,
					"status": "available",
					"title": "Seasonal Special",
					"synopses": {"small": "One-off special."}
				}
			]
		}
	}`

	results, err := parsePopularTVResponse([]byte(raw))
	if err != nil {
		t.Fatalf("parsePopularTVResponse error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 deduplicated popular results, got %d: %+v", len(results), results)
	}
	if results[0].PID != "p0123458" || results[0].Kind != "show" {
		t.Errorf("expected brand PID for multi-episode popular show, got: %+v", results[0])
	}
	if results[1].PID != "m0012352" || results[1].Kind != "episode" {
		t.Errorf("expected episode PID for one-off popular item, got: %+v", results[1])
	}
}

func TestSearchBBCAndLuckyWithMockServers(t *testing.T) {
	iblServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ibl/v1/new-search":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"new_search": {
					"query": "example radio",
					"results": [
						{
							"id": "p0tvshwz",
							"live": false,
							"type": "programme",
							"title": "Another TV Show",
							"count": 4,
							"status": "available",
							"master_brand": {"titles": {"medium": "BBC One"}}
						}
					]
				}
			}`))
		case "/ibl/v1/groups/popular/episodes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"group_episodes": {
					"count": 1,
					"elements": [
						{
							"id": "m0012352",
							"tleo_id": "m0012352",
							"live": false,
							"status": "available",
							"title": "Popular One-Off"
						}
					]
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer iblServer.Close()

	rmsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/experience/inline/search" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"data": [
					{
						"id": "container_search",
						"data": [
							{
								"type": "container_item",
								"id": "b0123456",
								"urn": "urn:bbc:radio:brand:b0123456",
								"titles": {"primary": "Example Radio"},
								"network": {"short_title": "Radio 4"}
							}
						]
					}
				]
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer rmsServer.Close()

	origIBL, origRMS := iblAPIBaseURL, rmsAPIBaseURL
	iblAPIBaseURL = iblServer.URL
	rmsAPIBaseURL = rmsServer.URL
	defer func() {
		iblAPIBaseURL = origIBL
		rmsAPIBaseURL = origRMS
	}()

	// Mixed search should rank exact title match ("Example Radio" on Radio) above unrelated TV match.
	results, err := SearchBBC("example radio", "all", 10)
	if err != nil {
		t.Fatalf("SearchBBC(all) failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 combined results, got %d", len(results))
	}
	if results[0].PID != "b0123456" || results[0].MediaType != "radio" {
		t.Errorf("expected exact-match Radio show first, got: %+v", results[0])
	}

	// Lucky with query should pick the top ranked match.
	luckyQuery, err := FetchLuckyResult("example radio", "all")
	if err != nil {
		t.Fatalf("FetchLuckyResult(query) failed: %v", err)
	}
	if luckyQuery.PID != "b0123456" {
		t.Errorf("expected lucky query result b0123456, got %+v", luckyQuery)
	}

	// Lucky with empty query should pick from popular TV.
	luckyPopular, err := FetchLuckyResult("", "all")
	if err != nil {
		t.Fatalf("FetchLuckyResult(empty) failed: %v", err)
	}
	if luckyPopular.PID != "m0012352" {
		t.Errorf("expected lucky popular result m0012352, got %+v", luckyPopular)
	}

	// Partial failure resilience: if RMS fails, type=all still returns TV results.
	rmsServer.Close()
	partialResults, err := SearchBBC("example radio", "all", 10)
	if err != nil {
		t.Fatalf("expected partial fallback when one upstream fails, got error: %v", err)
	}
	if len(partialResults) != 1 || partialResults[0].PID != "p0tvshwz" {
		t.Errorf("unexpected partial results: %+v", partialResults)
	}
}

func TestSearchAndLuckyHTTPHandlers(t *testing.T) {
	iblServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/ibl/v1/new-search" {
			_, _ = w.Write([]byte(`{"new_search":{"query":"test","results":[{"id":"p0123456","type":"programme","title":"Test Show","count":3,"status":"available"}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"group_episodes":{"count":1,"elements":[{"id":"m0012345","tleo_id":"m0012345","status":"available","title":"Lucky Show"}]}}`))
	}))
	defer iblServer.Close()

	origIBL := iblAPIBaseURL
	iblAPIBaseURL = iblServer.URL
	defer func() { iblAPIBaseURL = origIBL }()

	// Missing query -> 400
	req := httptest.NewRequest(http.MethodGet, "/search", nil)
	rec := httptest.NewRecorder()
	searchHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for empty query, got %d", rec.Code)
	}

	// Invalid type -> 400
	req = httptest.NewRequest(http.MethodGet, "/search?q=test&type=invalid", nil)
	rec = httptest.NewRecorder()
	searchHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid type, got %d", rec.Code)
	}

	// Valid TV search -> 200 JSON
	req = httptest.NewRequest(http.MethodGet, "/search?q=test&type=tv", nil)
	rec = httptest.NewRecorder()
	searchHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var searchResp struct {
		Results []SearchResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("decode search response: %v", err)
	}
	if len(searchResp.Results) != 1 || searchResp.Results[0].PID != "p0123456" {
		t.Errorf("unexpected search response: %+v", searchResp.Results)
	}

	// Lucky empty -> 200 JSON
	req = httptest.NewRequest(http.MethodGet, "/lucky", nil)
	rec = httptest.NewRecorder()
	luckyHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /lucky, got %d: %s", rec.Code, rec.Body.String())
	}
	var luckyResp struct {
		Result *SearchResult `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &luckyResp); err != nil {
		t.Fatalf("decode lucky response: %v", err)
	}
	if luckyResp.Result == nil || luckyResp.Result.PID != "m0012345" {
		t.Errorf("unexpected lucky response: %+v", luckyResp.Result)
	}
}

func TestWriteSearchResultsAndEpisodes(t *testing.T) {
	results := []SearchResult{
		{PID: "p0123456", MediaType: "tv", Kind: "show", EpisodeCount: 10, Channel: "BBC One", Title: "Example Show"},
		{PID: "b0123456", MediaType: "radio", Kind: "show", Channel: "Radio 4", Title: "Example Radio Show"},
	}

	var quietBuf bytes.Buffer
	if err := writeSearchResults(&quietBuf, results, false, true); err != nil {
		t.Fatalf("writeSearchResults(quiet) error: %v", err)
	}
	if got := strings.TrimSpace(quietBuf.String()); got != "p0123456\nb0123456" {
		t.Errorf("unexpected quiet output: %q", got)
	}

	var jsonBuf bytes.Buffer
	if err := writeSearchResults(&jsonBuf, results, true, false); err != nil {
		t.Fatalf("writeSearchResults(json) error: %v", err)
	}
	var decoded []SearchResult
	if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil || len(decoded) != 2 {
		t.Errorf("unexpected json output: %q (err=%v)", jsonBuf.String(), err)
	}

	series := &SeriesResult{
		Title:          "Example Show",
		CurrentSliceID: "s1",
		Slices:         []SeriesSlice{{ID: "s1", Title: "Series 1"}, {ID: "s2", Title: "Series 2"}},
		Episodes:       []SeriesEpisode{{ID: "m0012345", Title: "Example Show", Subtitle: "1. Pilot"}},
	}
	var epQuiet bytes.Buffer
	if err := writeSeriesEpisodes(&epQuiet, series, false, true); err != nil {
		t.Fatalf("writeSeriesEpisodes(quiet) error: %v", err)
	}
	if got := strings.TrimSpace(epQuiet.String()); got != "m0012345" {
		t.Errorf("unexpected quiet episodes output: %q", got)
	}

	var epTable bytes.Buffer
	if err := writeSeriesEpisodes(&epTable, series, false, false); err != nil {
		t.Fatalf("writeSeriesEpisodes(table) error: %v", err)
	}
	if !strings.Contains(epTable.String(), "m0012345") || !strings.Contains(epTable.String(), "Series 1 (s1) *") {
		t.Errorf("unexpected table episodes output:\n%s", epTable.String())
	}
}
