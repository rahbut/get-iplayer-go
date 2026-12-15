package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeSearchAndBrowseType(t *testing.T) {
	searchTests := []struct {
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

	for _, tc := range searchTests {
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

	browseTests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "tv", false},
		{"tv", "tv", false},
		{"iplayer", "tv", false},
		{"radio", "radio", false},
		{"sounds", "radio", false},
		{"all", "", true},
	}

	for _, tc := range browseTests {
		got, err := normalizeBrowseType(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("normalizeBrowseType(%q) expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("normalizeBrowseType(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("normalizeBrowseType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseIPlayerSearchResponseOmitsLiveTV(t *testing.T) {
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
					"labels": {"category": "Nature", "editorial_info": "New series"},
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
					"id": "p0999997",
					"live": false,
					"type": "live",
					"title": "Live Event By Type",
					"count": 1,
					"status": "available"
				},
				{
					"id": "p0999996",
					"live": false,
					"type": "programme",
					"title": "Live Child Only",
					"count": 1,
					"status": "available",
					"initial_children": [{"id": "m0099996", "live": true}]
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
	if show.Channel != "BBC One" || show.Category != "Nature" || show.Badge != "New series" {
		t.Errorf("unexpected show channel/category/badge: %+v", show)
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
						"id": "m0012344",
						"urn": "urn:bbc:radio:episode:m0012345",
						"titles": {"primary": "Example Radio Show", "entity_title": "Duplicate Episode"},
						"container": {"type": "brand", "id": "b0123456", "urn": "urn:bbc:radio:brand:b0123456"}
					},
					{
						"type": "playable_item",
						"id": "m0012348",
						"urn": "urn:bbc:radio:episode:m0012349",
						"image_url": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0111111.jpg",
						"titles": {"primary": "Example Radio Omnibus", "entity_title": "Episode 2"},
						"synopses": {"short": "Weekend omnibus."},
						"network": {"short_title": "Radio 4"},
						"container": {"type": "brand", "id": "b0999998", "urn": "urn:bbc:radio:brand:b0999998"}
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

func TestParseBrowseCategoriesAndProgrammes(t *testing.T) {
	tvCatRaw := `{
		"categories": [
			{"id": "documentaries", "title": "Documentaries", "kind": "genre"},
			{"id": "signed", "title": "Signed", "kind": "accessibility"},
			{"id": "films", "title": "Films", "kind": "genre"}
		]
	}`
	tvCats, err := parseIPlayerCategoriesResponse([]byte(tvCatRaw))
	if err != nil {
		t.Fatalf("parseIPlayerCategoriesResponse error: %v", err)
	}
	if len(tvCats) != 3 || tvCats[0].ID != "popular" || tvCats[1].ID != "documentaries" || tvCats[2].ID != "films" {
		t.Fatalf("unexpected TV categories: %+v", tvCats)
	}

	tvProgRaw := `{
		"category_programmes": {
			"count": 50,
			"page": 1,
			"per_page": 24,
			"elements": [
				{
					"id": "p0123456",
					"live": false,
					"type": "programme_large",
					"title": "Example Documentary",
					"count": 3,
					"status": "available",
					"master_brand": {"titles": {"medium": "BBC Two"}}
				},
				{
					"id": "p0999991",
					"live": true,
					"type": "programme_large",
					"title": "Live Broadcast",
					"status": "available"
				}
			]
		}
	}`
	tvPage, err := parseIPlayerCategoryProgrammesResponse([]byte(tvProgRaw), "documentaries", 1, 24)
	if err != nil {
		t.Fatalf("parseIPlayerCategoryProgrammesResponse error: %v", err)
	}
	if len(tvPage.Results) != 1 || tvPage.Results[0].PID != "p0123456" || !tvPage.HasMore || tvPage.Total != 50 {
		t.Errorf("unexpected TV category page: %+v", tvPage)
	}

	soundsCatRaw := `{
		"data": [
			{"id": "comedy", "title": "Comedy", "category_type": "genre"},
			{"id": "podcasts", "title": "Podcasts", "category_type": "format"},
			{"id": "weather", "title": "Weather", "category_type": "genre"},
			{"id": "animation", "title": "Animation", "category_type": "format"}
		]
	}`
	soundsCats, err := parseSoundsCategoriesResponse([]byte(soundsCatRaw))
	if err != nil {
		t.Fatalf("parseSoundsCategoriesResponse error: %v", err)
	}
	if len(soundsCats) != 2 || soundsCats[0].ID != "podcasts" || soundsCats[1].ID != "comedy" {
		t.Fatalf("unexpected Sounds categories: %+v", soundsCats)
	}

	soundsProgRaw := `{
		"total": 100,
		"limit": 24,
		"offset": 0,
		"data": [
			{
				"type": "playable_item",
				"id": "m0012340",
				"urn": "urn:bbc:radio:episode:m0012341",
				"image_url": "https://ichef.bbci.co.uk/images/ic/{recipe}/p0123456.jpg",
				"titles": {"primary": "Example Podcast", "entity_title": "Episode 1"},
				"network": {"short_title": "Radio 4"},
				"container": {
					"type": "brand",
					"id": "b0123456",
					"urn": "urn:bbc:radio:brand:b0123456",
					"title": "Example Podcast",
					"synopses": {"short": "Weekly podcast."}
				}
			},
			{
				"type": "playable_item",
				"id": "m0012342",
				"urn": "urn:bbc:radio:episode:m0012343",
				"titles": {"primary": "Standalone Audio", "entity_title": "Special"},
				"synopses": {"short": "One-off episode."},
				"network": {"short_title": "Radio 3"}
			},
			{
				"type": "playable_item",
				"id": "bbc_radio_one",
				"urn": "urn:bbc:radio:live:bbc_radio_one",
				"titles": {"primary": "Radio 1 Live"}
			}
		]
	}`
	soundsPage, err := parseSoundsCategoryProgrammesResponse([]byte(soundsProgRaw), "podcasts", 1, 24)
	if err != nil {
		t.Fatalf("parseSoundsCategoryProgrammesResponse error: %v", err)
	}
	if len(soundsPage.Results) != 2 || !soundsPage.HasMore || soundsPage.Total != 100 {
		t.Fatalf("unexpected Sounds category page: %+v", soundsPage)
	}
	if soundsPage.Results[0].PID != "b0123456" || soundsPage.Results[0].Kind != "show" {
		t.Errorf("expected brand container PID for Sounds show, got: %+v", soundsPage.Results[0])
	}
	if soundsPage.Results[1].PID != "m0012343" || soundsPage.Results[1].Kind != "episode" {
		t.Errorf("expected standalone episode PID from URN, got: %+v", soundsPage.Results[1])
	}
}

func TestParsePopularTVResponse(t *testing.T) {
	raw := `{
		"group_episodes": {
			"count": 50,
			"page": 1,
			"per_page": 24,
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
				},
				{
					"id": "m0012353",
					"live": true,
					"status": "available",
					"title": "Live News"
				}
			]
		}
	}`

	page, err := parsePopularTVResponse([]byte(raw), 1, 24)
	if err != nil {
		t.Fatalf("parsePopularTVResponse error: %v", err)
	}
	if len(page.Results) != 2 || !page.HasMore {
		t.Fatalf("expected 2 deduplicated non-live popular results with HasMore=true, got: %+v", page)
	}
	if page.Results[0].PID != "p0123458" || page.Results[0].Kind != "show" {
		t.Errorf("expected brand PID for multi-episode popular show, got: %+v", page.Results[0])
	}
	if page.Results[1].PID != "m0012352" || page.Results[1].Kind != "episode" {
		t.Errorf("expected episode PID for one-off popular item, got: %+v", page.Results[1])
	}
}

func TestSearchAndBrowseWithMockServers(t *testing.T) {
	iblServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ibl/v1/new-search":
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
		case "/ibl/v1/categories":
			_, _ = w.Write([]byte(`{"categories":[{"id":"documentaries","title":"Documentaries","kind":"genre"}]}`))
		case "/ibl/v1/categories/documentaries/programmes":
			_, _ = w.Write([]byte(`{"category_programmes":{"count":1,"page":1,"per_page":24,"elements":[{"id":"p0123456","type":"programme_large","title":"Example Doc","count":2,"status":"available"}]}}`))
		case "/ibl/v1/groups/popular/episodes":
			_, _ = w.Write([]byte(`{"group_episodes":{"count":1,"page":1,"per_page":24,"elements":[{"id":"m0012352","tleo_id":"m0012352","live":false,"status":"available","title":"Popular One-Off"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer iblServer.Close()

	rmsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/experience/inline/search":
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
		case "/v2/categories":
			_, _ = w.Write([]byte(`{"data":[{"id":"comedy","title":"Comedy","category_type":"genre"}]}`))
		case "/v2/programmes/playable":
			_, _ = w.Write([]byte(`{"total":1,"limit":24,"offset":0,"data":[{"type":"playable_item","id":"m0012348","urn":"urn:bbc:radio:episode:m0012349","titles":{"primary":"Comedy Show"},"container":{"type":"brand","id":"b0123456","title":"Comedy Show"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer rmsServer.Close()

	origIBL, origRMS := iblAPIBaseURL, rmsAPIBaseURL
	iblAPIBaseURL = iblServer.URL
	rmsAPIBaseURL = rmsServer.URL
	defer func() {
		iblAPIBaseURL = origIBL
		rmsAPIBaseURL = origRMS
	}()

	// Mixed search ranks exact title match ("Example Radio" on Radio) above unrelated TV match.
	results, err := SearchBBC("example radio", "all", 10)
	if err != nil {
		t.Fatalf("SearchBBC(all) failed: %v", err)
	}
	if len(results) != 2 || results[0].PID != "b0123456" {
		t.Errorf("unexpected combined search results: %+v", results)
	}

	// Browse TV categories & category programmes
	tvCats, err := FetchBrowseCategories("tv")
	if err != nil || len(tvCats) != 2 || tvCats[0].ID != "popular" || tvCats[1].ID != "documentaries" {
		t.Fatalf("unexpected FetchBrowseCategories(tv): %+v (err=%v)", tvCats, err)
	}

	popPage, err := FetchBrowseCategory("tv", "popular", 1, 24)
	if err != nil || len(popPage.Results) != 1 || popPage.Results[0].PID != "m0012352" {
		t.Fatalf("unexpected FetchBrowseCategory(tv, popular): %+v (err=%v)", popPage, err)
	}

	docPage, err := FetchBrowseCategory("tv", "documentaries", 1, 24)
	if err != nil || len(docPage.Results) != 1 || docPage.Results[0].PID != "p0123456" {
		t.Fatalf("unexpected FetchBrowseCategory(tv, documentaries): %+v (err=%v)", docPage, err)
	}

	// Browse Radio categories & programmes
	radioCats, err := FetchBrowseCategories("radio")
	if err != nil || len(radioCats) != 1 || radioCats[0].ID != "comedy" {
		t.Fatalf("unexpected FetchBrowseCategories(radio): %+v (err=%v)", radioCats, err)
	}

	radioPage, err := FetchBrowseCategory("radio", "comedy", 1, 24)
	if err != nil || len(radioPage.Results) != 1 || radioPage.Results[0].PID != "b0123456" {
		t.Fatalf("unexpected FetchBrowseCategory(radio, comedy): %+v (err=%v)", radioPage, err)
	}

	// Partial failure resilience: if RMS fails, type=all search still returns TV results.
	rmsServer.Close()
	partialResults, err := SearchBBC("example radio", "all", 10)
	if err != nil {
		t.Fatalf("expected partial fallback when one upstream fails, got error: %v", err)
	}
	if len(partialResults) != 1 || partialResults[0].PID != "p0tvshwz" {
		t.Errorf("unexpected partial results: %+v", partialResults)
	}
}

func TestSearchAndBrowseHTTPHandlers(t *testing.T) {
	iblServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ibl/v1/new-search":
			_, _ = w.Write([]byte(`{"new_search":{"query":"test","results":[{"id":"p0123456","type":"programme","title":"Test Show","count":3,"status":"available"}]}}`))
		case "/ibl/v1/categories":
			_, _ = w.Write([]byte(`{"categories":[{"id":"films","title":"Films","kind":"genre"}]}`))
		case "/ibl/v1/categories/films/programmes":
			_, _ = w.Write([]byte(`{"category_programmes":{"count":1,"page":1,"per_page":24,"elements":[{"id":"m0012345","type":"episode","title":"Example Film","status":"available"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer iblServer.Close()

	origIBL := iblAPIBaseURL
	iblAPIBaseURL = iblServer.URL
	defer func() { iblAPIBaseURL = origIBL }()

	// /search missing query -> 400
	req := httptest.NewRequest(http.MethodGet, "/search", nil)
	rec := httptest.NewRecorder()
	searchHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for empty query, got %d", rec.Code)
	}

	// /search invalid type -> 400
	req = httptest.NewRequest(http.MethodGet, "/search?q=test&type=invalid", nil)
	rec = httptest.NewRecorder()
	searchHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid type, got %d", rec.Code)
	}

	// /search valid TV -> 200
	req = httptest.NewRequest(http.MethodGet, "/search?q=test&type=tv", nil)
	rec = httptest.NewRecorder()
	searchHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// /browse invalid type -> 400
	req = httptest.NewRequest(http.MethodGet, "/browse?type=all", nil)
	rec = httptest.NewRecorder()
	browseHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid browse type, got %d", rec.Code)
	}

	// /browse categories -> 200
	req = httptest.NewRequest(http.MethodGet, "/browse?type=tv", nil)
	rec = httptest.NewRecorder()
	browseHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /browse categories, got %d: %s", rec.Code, rec.Body.String())
	}
	var catResp struct {
		Categories []BrowseCategory `json:"categories"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &catResp); err != nil || len(catResp.Categories) != 2 {
		t.Fatalf("unexpected /browse categories response: %s (err=%v)", rec.Body.String(), err)
	}

	// /browse category programmes -> 200
	req = httptest.NewRequest(http.MethodGet, "/browse?type=tv&category=films&page=1", nil)
	rec = httptest.NewRecorder()
	browseHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /browse category, got %d: %s", rec.Code, rec.Body.String())
	}
	var pageResp BrowsePageResult
	if err := json.Unmarshal(rec.Body.Bytes(), &pageResp); err != nil || len(pageResp.Results) != 1 || pageResp.Results[0].PID != "m0012345" {
		t.Fatalf("unexpected /browse page response: %s (err=%v)", rec.Body.String(), err)
	}
}

func TestWriteCLIOutputs(t *testing.T) {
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

	cats := []BrowseCategory{
		{ID: "popular", MediaType: "tv", Title: "Popular"},
		{ID: "documentaries", MediaType: "tv", Title: "Documentaries"},
	}
	var catQuiet bytes.Buffer
	if err := writeBrowseCategories(&catQuiet, cats, false, true); err != nil {
		t.Fatalf("writeBrowseCategories(quiet) error: %v", err)
	}
	if got := strings.TrimSpace(catQuiet.String()); got != "popular\ndocumentaries" {
		t.Errorf("unexpected quiet categories output: %q", got)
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
