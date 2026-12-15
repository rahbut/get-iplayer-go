package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultSearchLimit   = 24
	defaultPopularLimit  = 40
	searchUserAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	searchHTTPTimeout    = 10 * time.Second
	searchImageRecipe    = "640x360"
	soundsImageRecipe    = "480x480"
)

// Base URLs for BBC's public JSON discovery APIs (overridable in unit tests).
var (
	iblAPIBaseURL = "https://ibl.api.bbc.co.uk"
	rmsAPIBaseURL = "https://rms.api.bbc.co.uk"
)

// SearchResult represents a normalized BBC iPlayer (TV) or BBC Sounds (Radio) item.
type SearchResult struct {
	PID          string `json:"pid"`
	Title        string `json:"title"`
	Subtitle     string `json:"subtitle,omitempty"`
	Synopsis     string `json:"synopsis,omitempty"`
	ImageURL     string `json:"image_url,omitempty"`
	MediaType    string `json:"media_type"` // "tv" or "radio"
	Kind         string `json:"kind"`       // "show" or "episode"
	Channel      string `json:"channel,omitempty"`
	Category     string `json:"category,omitempty"`
	EpisodeCount int    `json:"episode_count,omitempty"`
	URL          string `json:"url,omitempty"`
}

// normalizeSearchType validates and normalizes a media-type filter ("all", "tv", "radio").
func normalizeSearchType(mediaType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "", "all":
		return "all", nil
	case "tv", "iplayer", "video":
		return "tv", nil
	case "radio", "sounds", "audio":
		return "radio", nil
	default:
		return "", fmt.Errorf("invalid search type %q (expected all, tv, or radio)", mediaType)
	}
}

func formatBBCImageURL(tmpl, recipe string) string {
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" {
		return ""
	}
	return strings.ReplaceAll(tmpl, "{recipe}", recipe)
}

func fetchSearchJSON(client *http.Client, targetURL string) ([]byte, error) {
	req, err := http.NewRequest("GET", targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", searchUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

// --- BBC iPlayer (iBL) response structures ---

type iblNewSearchResponse struct {
	NewSearch struct {
		Query   string             `json:"query"`
		Results []iblSearchProgram `json:"results"`
	} `json:"new_search"`
}

type iblSearchProgram struct {
	ID       string `json:"id"`
	Live     bool   `json:"live"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Count    int    `json:"count"`
	Status   string `json:"status"`
	Images   struct {
		Standard            string `json:"standard"`
		Promotional         string `json:"promotional"`
		PromotionalWithLogo string `json:"promotional_with_logo"`
	} `json:"images"`
	Synopses struct {
		Small  string `json:"small"`
		Medium string `json:"medium"`
	} `json:"synopses"`
	Labels struct {
		Category string `json:"category"`
	} `json:"labels"`
	MasterBrand struct {
		Titles struct {
			Small  string `json:"small"`
			Medium string `json:"medium"`
			Large  string `json:"large"`
		} `json:"titles"`
	} `json:"master_brand"`
	InitialChildren []struct {
		ID                string `json:"id"`
		Title             string `json:"title"`
		Subtitle          string `json:"subtitle"`
		EditorialSubtitle string `json:"editorial_subtitle"`
		Live              bool   `json:"live"`
	} `json:"initial_children"`
}

func parseIPlayerSearchResponse(body []byte) ([]SearchResult, error) {
	var payload iblNewSearchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse iPlayer search JSON: %w", err)
	}

	results := make([]SearchResult, 0, len(payload.NewSearch.Results))
	for _, item := range payload.NewSearch.Results {
		if item.Live || item.ID == "" {
			continue
		}
		if item.Status != "" && !strings.EqualFold(item.Status, "available") {
			continue
		}

		pid := strings.TrimSpace(item.ID)
		kind := "show"
		subtitle := strings.TrimSpace(item.Subtitle)
		itemURL := fmt.Sprintf("https://www.bbc.co.uk/iplayer/episodes/%s", pid)

		// Single-episode programmes / films: use the playable episode PID directly
		// so clicking opens Ready to Download instead of a 1-item Season Explorer.
		if item.Count == 1 && len(item.InitialChildren) > 0 {
			child := item.InitialChildren[0]
			if !child.Live && pidRegex.MatchString(strings.TrimSpace(child.ID)) {
				pid = strings.TrimSpace(child.ID)
				kind = "episode"
				itemURL = fmt.Sprintf("https://www.bbc.co.uk/iplayer/episode/%s", pid)
				if subtitle == "" {
					if s := strings.TrimSpace(child.EditorialSubtitle); s != "" {
						subtitle = s
					} else {
						subtitle = strings.TrimSpace(child.Subtitle)
					}
				}
			}
		} else if strings.EqualFold(item.Type, "episode") {
			kind = "episode"
			itemURL = fmt.Sprintf("https://www.bbc.co.uk/iplayer/episode/%s", pid)
		}

		if !pidRegex.MatchString(pid) {
			continue
		}

		synopsis := strings.TrimSpace(item.Synopses.Small)
		if synopsis == "" {
			synopsis = strings.TrimSpace(item.Synopses.Medium)
		}

		imageTmpl := item.Images.Standard
		if imageTmpl == "" {
			imageTmpl = item.Images.Promotional
		}
		if imageTmpl == "" {
			imageTmpl = item.Images.PromotionalWithLogo
		}

		channel := strings.TrimSpace(item.MasterBrand.Titles.Medium)
		if channel == "" {
			channel = strings.TrimSpace(item.MasterBrand.Titles.Large)
		}
		if channel == "" {
			channel = strings.TrimSpace(item.MasterBrand.Titles.Small)
		}

		results = append(results, SearchResult{
			PID:          pid,
			Title:        strings.TrimSpace(item.Title),
			Subtitle:     subtitle,
			Synopsis:     synopsis,
			ImageURL:     formatBBCImageURL(imageTmpl, searchImageRecipe),
			MediaType:    "tv",
			Kind:         kind,
			Channel:      channel,
			Category:     strings.TrimSpace(item.Labels.Category),
			EpisodeCount: item.Count,
			URL:          itemURL,
		})
	}

	return results, nil
}

// --- BBC Sounds (RMS) response structures ---

type rmsInlineSearchResponse struct {
	Data []rmsSearchModule `json:"data"`
}

type rmsSearchModule struct {
	ID   string          `json:"id"`
	Type string          `json:"type"`
	Data []rmsSearchItem `json:"data"`
}

type rmsSearchItem struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	URN      string `json:"urn"`
	ImageURL string `json:"image_url"`
	Titles   struct {
		Primary     string `json:"primary"`
		Secondary   string `json:"secondary"`
		Tertiary    string `json:"tertiary"`
		EntityTitle string `json:"entity_title"`
	} `json:"titles"`
	Synopses struct {
		Short  string `json:"short"`
		Medium string `json:"medium"`
	} `json:"synopses"`
	Network struct {
		ShortTitle string `json:"short_title"`
		Title      string `json:"title"`
	} `json:"network"`
	PlayableCount int `json:"playable_count"`
}

func parseSoundsSearchResponse(body []byte) ([]SearchResult, error) {
	var payload rmsInlineSearchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse BBC Sounds search JSON: %w", err)
	}

	var results []SearchResult
	for _, mod := range payload.Data {
		if mod.ID != "container_search" && mod.ID != "playable_search" {
			continue
		}

		for _, item := range mod.Data {
			var pid, kind, itemURL string
			switch item.Type {
			case "container_item":
				pid = strings.TrimSpace(item.ID)
				if !pidRegex.MatchString(pid) {
					pid = extractPIDFromURN(item.URN)
				}
				kind = "show"
				itemURL = fmt.Sprintf("https://www.bbc.co.uk/sounds/brand/%s", pid)
			case "playable_item":
				// For playable_item, item.ID is the version PID (VPID); extract the episode PID from urn.
				if strings.Contains(strings.ToLower(item.URN), ":live:") {
					continue
				}
				pid = extractPIDFromURN(item.URN)
				kind = "episode"
				itemURL = fmt.Sprintf("https://www.bbc.co.uk/sounds/play/%s", pid)
			default:
				continue
			}

			if !pidRegex.MatchString(pid) {
				continue
			}

			primary := strings.TrimSpace(item.Titles.Primary)
			secondary := strings.TrimSpace(item.Titles.Secondary)
			entityTitle := strings.TrimSpace(item.Titles.EntityTitle)

			title := primary
			subtitle := secondary
			if kind == "episode" && entityTitle != "" && primary != "" && !strings.EqualFold(primary, entityTitle) {
				title = primary
				subtitle = entityTitle
			} else if title == "" {
				title = entityTitle
				if title == "" {
					title = secondary
				}
			}

			synopsis := strings.TrimSpace(item.Synopses.Short)
			if synopsis == "" {
				synopsis = strings.TrimSpace(item.Synopses.Medium)
			}

			channel := strings.TrimSpace(item.Network.ShortTitle)
			if channel == "" {
				channel = strings.TrimSpace(item.Network.Title)
			}

			results = append(results, SearchResult{
				PID:          pid,
				Title:        title,
				Subtitle:     subtitle,
				Synopsis:     synopsis,
				ImageURL:     formatBBCImageURL(item.ImageURL, soundsImageRecipe),
				MediaType:    "radio",
				Kind:         kind,
				Channel:      channel,
				EpisodeCount: item.PlayableCount,
				URL:          itemURL,
			})
		}
	}

	return results, nil
}

// --- BBC iPlayer Popular (iBL) response structures ---

type iblPopularResponse struct {
	GroupEpisodes struct {
		Count    int                 `json:"count"`
		Elements []iblPopularElement `json:"elements"`
	} `json:"group_episodes"`
}

type iblPopularElement struct {
	ID       string `json:"id"`
	TleoID   string `json:"tleo_id"`
	Live     bool   `json:"live"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Status   string `json:"status"`
	Images   struct {
		Standard            string `json:"standard"`
		Promotional         string `json:"promotional"`
		PromotionalWithLogo string `json:"promotional_with_logo"`
	} `json:"images"`
	Synopses struct {
		Small  string `json:"small"`
		Medium string `json:"medium"`
	} `json:"synopses"`
	Labels struct {
		Category string `json:"category"`
	} `json:"labels"`
	MasterBrand struct {
		Titles struct {
			Small  string `json:"small"`
			Medium string `json:"medium"`
			Large  string `json:"large"`
		} `json:"titles"`
	} `json:"master_brand"`
}

func parsePopularTVResponse(body []byte) ([]SearchResult, error) {
	var payload iblPopularResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse iPlayer popular JSON: %w", err)
	}

	seen := make(map[string]bool)
	results := make([]SearchResult, 0, len(payload.GroupEpisodes.Elements))
	for _, el := range payload.GroupEpisodes.Elements {
		if el.Live {
			continue
		}
		if el.Status != "" && !strings.EqualFold(el.Status, "available") {
			continue
		}

		epPID := strings.TrimSpace(el.ID)
		tleoPID := strings.TrimSpace(el.TleoID)

		pid := epPID
		kind := "episode"
		itemURL := fmt.Sprintf("https://www.bbc.co.uk/iplayer/episode/%s", pid)

		// If the popular episode belongs to a broader brand/show, link to the brand
		// so Season Explorer opens for series while one-offs (tleo_id == id) open directly.
		if tleoPID != "" && tleoPID != epPID && pidRegex.MatchString(tleoPID) {
			pid = tleoPID
			kind = "show"
			itemURL = fmt.Sprintf("https://www.bbc.co.uk/iplayer/episodes/%s", pid)
		}

		if !pidRegex.MatchString(pid) || seen[pid] {
			continue
		}
		seen[pid] = true

		synopsis := strings.TrimSpace(el.Synopses.Small)
		if synopsis == "" {
			synopsis = strings.TrimSpace(el.Synopses.Medium)
		}

		imageTmpl := el.Images.Standard
		if imageTmpl == "" {
			imageTmpl = el.Images.Promotional
		}
		if imageTmpl == "" {
			imageTmpl = el.Images.PromotionalWithLogo
		}

		channel := strings.TrimSpace(el.MasterBrand.Titles.Medium)
		if channel == "" {
			channel = strings.TrimSpace(el.MasterBrand.Titles.Large)
		}
		if channel == "" {
			channel = strings.TrimSpace(el.MasterBrand.Titles.Small)
		}

		results = append(results, SearchResult{
			PID:       pid,
			Title:     strings.TrimSpace(el.Title),
			Subtitle:  strings.TrimSpace(el.Subtitle),
			Synopsis:  synopsis,
			ImageURL:  formatBBCImageURL(imageTmpl, searchImageRecipe),
			MediaType: "tv",
			Kind:      kind,
			Channel:   channel,
			Category:  strings.TrimSpace(el.Labels.Category),
			URL:       itemURL,
		})
	}

	return results, nil
}

func searchIPlayerTV(client *http.Client, query string) ([]SearchResult, error) {
	searchURL := fmt.Sprintf("%s/ibl/v1/new-search?q=%s", strings.TrimRight(iblAPIBaseURL, "/"), url.QueryEscape(query))
	body, err := fetchSearchJSON(client, searchURL)
	if err != nil {
		return nil, fmt.Errorf("iPlayer search failed: %w", err)
	}
	return parseIPlayerSearchResponse(body)
}

func searchBBCSounds(client *http.Client, query string) ([]SearchResult, error) {
	searchURL := fmt.Sprintf("%s/v2/experience/inline/search?q=%s", strings.TrimRight(rmsAPIBaseURL, "/"), url.QueryEscape(query))
	body, err := fetchSearchJSON(client, searchURL)
	if err != nil {
		return nil, fmt.Errorf("BBC Sounds search failed: %w", err)
	}
	return parseSoundsSearchResponse(body)
}

// titleMatchRank assigns a lightweight relevance tier for merging TV and Radio results.
// Lower rank means a stronger title match.
func titleMatchRank(title, query string) int {
	t := strings.ToLower(strings.TrimSpace(title))
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || t == "" {
		return 3
	}
	if t == q {
		return 0
	}
	if strings.HasPrefix(t, q) {
		return 1
	}
	if strings.Contains(t, q) {
		return 2
	}
	return 3
}

func mergeAndRankResults(query string, tvResults, radioResults []SearchResult, limit int) []SearchResult {
	combined := make([]SearchResult, 0, len(tvResults)+len(radioResults))
	seen := make(map[string]bool, len(tvResults)+len(radioResults))

	for _, r := range tvResults {
		if !seen[r.PID] {
			seen[r.PID] = true
			combined = append(combined, r)
		}
	}
	for _, r := range radioResults {
		if !seen[r.PID] {
			seen[r.PID] = true
			combined = append(combined, r)
		}
	}

	// Preserve BBC's native ordering within each relevance tier, while surfacing exact/prefix
	// title matches and preferring shows over individual episodes in mixed searches.
	if len(tvResults) > 0 && len(radioResults) > 0 {
		sort.SliceStable(combined, func(i, j int) bool {
			ri := titleMatchRank(combined[i].Title, query)
			rj := titleMatchRank(combined[j].Title, query)
			if ri != rj {
				return ri < rj
			}
			iIsShow := combined[i].Kind == "show"
			jIsShow := combined[j].Kind == "show"
			if iIsShow != jIsShow {
				return iIsShow
			}
			return false
		})
	}

	if limit > 0 && len(combined) > limit {
		combined = combined[:limit]
	}

	return combined
}

// SearchBBC queries BBC iPlayer (TV) and/or BBC Sounds (Radio) live JSON APIs
// and returns normalized, deduplicated results.
func SearchBBC(query, mediaType string, limit int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("search query cannot be empty")
	}

	normType, err := normalizeSearchType(mediaType)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: searchHTTPTimeout}

	switch normType {
	case "tv":
		tvResults, err := searchIPlayerTV(client, query)
		if err != nil {
			return nil, err
		}
		return mergeAndRankResults(query, tvResults, nil, limit), nil

	case "radio":
		radioResults, err := searchBBCSounds(client, query)
		if err != nil {
			return nil, err
		}
		return mergeAndRankResults(query, nil, radioResults, limit), nil

	default: // "all"
		var (
			wg           sync.WaitGroup
			tvResults    []SearchResult
			radioResults []SearchResult
			tvErr        error
			radioErr     error
		)

		wg.Add(2)
		go func() {
			defer wg.Done()
			tvResults, tvErr = searchIPlayerTV(client, query)
		}()
		go func() {
			defer wg.Done()
			radioResults, radioErr = searchBBCSounds(client, query)
		}()
		wg.Wait()

		if tvErr != nil && radioErr != nil {
			return nil, fmt.Errorf("search failed (%v; %v)", tvErr, radioErr)
		}

		return mergeAndRankResults(query, tvResults, radioResults, limit), nil
	}
}

// FetchPopularTV returns popular BBC iPlayer programmes.
func FetchPopularTV(limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = defaultPopularLimit
	}
	client := &http.Client{Timeout: searchHTTPTimeout}
	popularURL := fmt.Sprintf("%s/ibl/v1/groups/popular/episodes?per_page=%d", strings.TrimRight(iblAPIBaseURL, "/"), limit)
	body, err := fetchSearchJSON(client, popularURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch popular programmes: %w", err)
	}
	results, err := parsePopularTVResponse(body)
	if err != nil {
		return nil, err
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// FetchLuckyResult implements "I'm Feeling Lucky":
// - If query is non-empty, returns the top matching search result.
// - If query is empty, returns a random popular BBC iPlayer programme.
func FetchLuckyResult(query, mediaType string) (*SearchResult, error) {
	query = strings.TrimSpace(query)
	if query != "" {
		results, err := SearchBBC(query, mediaType, 1)
		if err != nil {
			return nil, err
		}
		if len(results) == 0 {
			return nil, fmt.Errorf("no results found for %q", query)
		}
		res := results[0]
		return &res, nil
	}

	popular, err := FetchPopularTV(defaultPopularLimit)
	if err != nil {
		return nil, err
	}
	if len(popular) == 0 {
		return nil, errors.New("no popular programmes available")
	}
	pick := popular[rand.IntN(len(popular))]
	return &pick, nil
}
