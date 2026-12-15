package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultSearchLimit = 24
	defaultBrowseLimit = 24
	maxBrowseLimit     = 40
	searchUserAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	searchHTTPTimeout  = 10 * time.Second
	searchImageRecipe  = "640x360"
	soundsImageRecipe  = "480x480"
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
	Badge        string `json:"badge,omitempty"`
	EpisodeCount int    `json:"episode_count,omitempty"`
	URL          string `json:"url,omitempty"`
}

// BrowseCategory represents a browseable BBC iPlayer or BBC Sounds category.
type BrowseCategory struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	MediaType string `json:"media_type"` // "tv" or "radio"
	Kind      string `json:"kind,omitempty"`
}

// BrowsePageResult holds one paginated page of programmes for a category.
type BrowsePageResult struct {
	MediaType  string         `json:"media_type"`
	CategoryID string         `json:"category_id"`
	Page       int            `json:"page"`
	PerPage    int            `json:"per_page"`
	Total      int            `json:"total,omitempty"`
	HasMore    bool           `json:"has_more"`
	Results    []SearchResult `json:"results"`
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

// normalizeBrowseType validates and normalizes a browse media type ("tv" or "radio").
func normalizeBrowseType(mediaType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "", "tv", "iplayer", "video":
		return "tv", nil
	case "radio", "sounds", "audio":
		return "radio", nil
	default:
		return "", fmt.Errorf("invalid browse type %q (expected tv or radio)", mediaType)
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

type iblCategoriesResponse struct {
	Categories []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Kind  string `json:"kind"`
	} `json:"categories"`
}

type iblCategoryProgrammesResponse struct {
	CategoryProgrammes struct {
		Count    int                `json:"count"`
		Page     int                `json:"page"`
		PerPage  int                `json:"per_page"`
		Elements []iblSearchProgram `json:"elements"`
	} `json:"category_programmes"`
}

type iblSearchProgram struct {
	ID            string `json:"id"`
	Live          bool   `json:"live"`
	Type          string `json:"type"`
	ProgrammeType string `json:"programme_type"`
	Title         string `json:"title"`
	Subtitle      string `json:"subtitle"`
	Count         int    `json:"count"`
	Status        string `json:"status"`
	Images        struct {
		Standard            string `json:"standard"`
		Promotional         string `json:"promotional"`
		PromotionalWithLogo string `json:"promotional_with_logo"`
	} `json:"images"`
	Synopses struct {
		Small  string `json:"small"`
		Medium string `json:"medium"`
	} `json:"synopses"`
	Labels struct {
		Category      string `json:"category"`
		Editorial     string `json:"editorial"`
		EditorialInfo string `json:"editorial_info"`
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
		Type              string `json:"type"`
	} `json:"initial_children"`
}

func isLiveIPlayerItem(item iblSearchProgram) bool {
	if item.Live {
		return true
	}
	if strings.EqualFold(item.Type, "live") || strings.EqualFold(item.ProgrammeType, "live") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.ID)), "live:") {
		return true
	}
	// If BBC flags all initial children as live streams, skip the item.
	if len(item.InitialChildren) > 0 {
		allLive := true
		for _, child := range item.InitialChildren {
			if !child.Live && !strings.EqualFold(child.Type, "live") {
				allLive = false
				break
			}
		}
		if allLive {
			return true
		}
	}
	return false
}

func parseIPlayerPrograms(items []iblSearchProgram) []SearchResult {
	results := make([]SearchResult, 0, len(items))
	seen := make(map[string]bool, len(items))

	for _, item := range items {
		if isLiveIPlayerItem(item) || item.ID == "" {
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
			if !child.Live && !strings.EqualFold(child.Type, "live") && pidRegex.MatchString(strings.TrimSpace(child.ID)) {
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

		if !pidRegex.MatchString(pid) || seen[pid] {
			continue
		}
		seen[pid] = true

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

		badge := strings.TrimSpace(item.Labels.EditorialInfo)
		if badge == "" {
			badge = strings.TrimSpace(item.Labels.Editorial)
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
			Badge:        badge,
			EpisodeCount: item.Count,
			URL:          itemURL,
		})
	}

	return results
}

func parseIPlayerSearchResponse(body []byte) ([]SearchResult, error) {
	var payload iblNewSearchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse iPlayer search JSON: %w", err)
	}
	return parseIPlayerPrograms(payload.NewSearch.Results), nil
}

func parseIPlayerCategoriesResponse(body []byte) ([]BrowseCategory, error) {
	var payload iblCategoriesResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse iPlayer categories JSON: %w", err)
	}

	categories := []BrowseCategory{
		{ID: "popular", Title: "Popular", MediaType: "tv", Kind: "featured"},
	}

	seen := map[string]bool{"popular": true}
	for _, cat := range payload.Categories {
		id := strings.TrimSpace(cat.ID)
		title := strings.TrimSpace(cat.Title)
		kind := strings.ToLower(strings.TrimSpace(cat.Kind))
		if id == "" || title == "" || seen[id] {
			continue
		}
		// Omit accessibility duplicate filters (audio-described / signed) to keep browsing focused.
		if kind == "accessibility" {
			continue
		}
		seen[id] = true
		categories = append(categories, BrowseCategory{
			ID:        id,
			Title:     title,
			MediaType: "tv",
			Kind:      kind,
		})
	}

	return categories, nil
}

func parseIPlayerCategoryProgrammesResponse(body []byte, categoryID string, page, perPage int) (*BrowsePageResult, error) {
	var payload iblCategoryProgrammesResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse iPlayer category programmes JSON: %w", err)
	}

	cp := payload.CategoryProgrammes
	if cp.Page > 0 {
		page = cp.Page
	}
	if cp.PerPage > 0 {
		perPage = cp.PerPage
	}

	results := parseIPlayerPrograms(cp.Elements)
	hasMore := cp.Count > page*perPage && len(cp.Elements) > 0

	return &BrowsePageResult{
		MediaType:  "tv",
		CategoryID: categoryID,
		Page:       page,
		PerPage:    perPage,
		Total:      cp.Count,
		HasMore:    hasMore,
		Results:    results,
	}, nil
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

type rmsCategoriesResponse struct {
	Data []struct {
		ID           string `json:"id"`
		Title        string `json:"title"`
		CategoryType string `json:"category_type"`
	} `json:"data"`
}

type rmsPlayableListResponse struct {
	Total  int             `json:"total"`
	Limit  int             `json:"limit"`
	Offset int             `json:"offset"`
	Data   []rmsSearchItem `json:"data"`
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
	Container *struct {
		Type     string `json:"type"`
		ID       string `json:"id"`
		URN      string `json:"urn"`
		Title    string `json:"title"`
		Synopses struct {
			Short  string `json:"short"`
			Medium string `json:"medium"`
		} `json:"synopses"`
	} `json:"container"`
	PlayableCount int `json:"playable_count"`
}

func parseSoundsSearchResponse(body []byte) ([]SearchResult, error) {
	var payload rmsInlineSearchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse BBC Sounds search JSON: %w", err)
	}

	// Pass 1: collect all Show PIDs from container_search so we can skip redundant
	// individual episodes from playable_search when their parent Show is already listed.
	showPIDs := make(map[string]bool)
	for _, mod := range payload.Data {
		if mod.ID != "container_search" {
			continue
		}
		for _, item := range mod.Data {
			if item.Type != "container_item" {
				continue
			}
			pid := strings.TrimSpace(item.ID)
			if !pidRegex.MatchString(pid) {
				pid = extractPIDFromURN(item.URN)
			}
			if pidRegex.MatchString(pid) {
				showPIDs[pid] = true
			}
		}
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
				if item.Container != nil {
					parentPID := strings.TrimSpace(item.Container.ID)
					if !pidRegex.MatchString(parentPID) {
						parentPID = extractPIDFromURN(item.Container.URN)
					}
					if showPIDs[parentPID] {
						continue
					}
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

func parseSoundsCategoriesResponse(body []byte) ([]BrowseCategory, error) {
	var payload rmsCategoriesResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse BBC Sounds categories JSON: %w", err)
	}

	allowedFormats := map[string]bool{
		"podcasts":      true,
		"documentaries": true,
		"audiobooks":    true,
	}

	var categories []BrowseCategory
	seen := make(map[string]bool)
	for _, cat := range payload.Data {
		id := strings.TrimSpace(cat.ID)
		title := strings.TrimSpace(cat.Title)
		catType := strings.ToLower(strings.TrimSpace(cat.CategoryType))
		if id == "" || title == "" || seen[id] || id == "weather" {
			continue
		}
		if catType != "genre" && !allowedFormats[id] {
			continue
		}
		seen[id] = true
		categories = append(categories, BrowseCategory{
			ID:        id,
			Title:     title,
			MediaType: "radio",
			Kind:      catType,
		})
	}

	// Put Podcasts first as a natural entry point, then sort remaining alphabetically.
	sort.SliceStable(categories, func(i, j int) bool {
		if categories[i].ID == "podcasts" {
			return true
		}
		if categories[j].ID == "podcasts" {
			return false
		}
		return strings.ToLower(categories[i].Title) < strings.ToLower(categories[j].Title)
	})

	return categories, nil
}

func parseSoundsCategoryProgrammesResponse(body []byte, categoryID string, page, perPage int) (*BrowsePageResult, error) {
	var payload rmsPlayableListResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse BBC Sounds category programmes JSON: %w", err)
	}

	seen := make(map[string]bool, len(payload.Data))
	results := make([]SearchResult, 0, len(payload.Data))

	for _, item := range payload.Data {
		if item.Type != "playable_item" {
			continue
		}
		if strings.Contains(strings.ToLower(item.URN), ":live:") {
			continue
		}

		// Prefer the parent brand/series container PID so browsing shows lets users pick episodes,
		// falling back to the standalone episode PID when there is no container.
		var pid, kind, itemURL, title, subtitle, synopsis string
		if item.Container != nil {
			containerPID := strings.TrimSpace(item.Container.ID)
			if !pidRegex.MatchString(containerPID) {
				containerPID = extractPIDFromURN(item.Container.URN)
			}
			if pidRegex.MatchString(containerPID) {
				pid = containerPID
				kind = "show"
				if strings.EqualFold(item.Container.Type, "series") {
					itemURL = fmt.Sprintf("https://www.bbc.co.uk/sounds/series/%s", pid)
				} else {
					itemURL = fmt.Sprintf("https://www.bbc.co.uk/sounds/brand/%s", pid)
				}
				title = strings.TrimSpace(item.Container.Title)
				synopsis = strings.TrimSpace(item.Container.Synopses.Short)
				if synopsis == "" {
					synopsis = strings.TrimSpace(item.Container.Synopses.Medium)
				}
			}
		}

		if pid == "" {
			pid = extractPIDFromURN(item.URN)
			kind = "episode"
			itemURL = fmt.Sprintf("https://www.bbc.co.uk/sounds/play/%s", pid)
		}

		if !pidRegex.MatchString(pid) || seen[pid] {
			continue
		}
		seen[pid] = true

		if title == "" {
			title = strings.TrimSpace(item.Titles.Primary)
		}
		if kind == "episode" {
			if et := strings.TrimSpace(item.Titles.EntityTitle); et != "" && !strings.EqualFold(et, title) {
				subtitle = et
			} else if sec := strings.TrimSpace(item.Titles.Secondary); sec != "" && !strings.EqualFold(sec, title) {
				subtitle = sec
			}
		}
		if synopsis == "" {
			synopsis = strings.TrimSpace(item.Synopses.Short)
			if synopsis == "" {
				synopsis = strings.TrimSpace(item.Synopses.Medium)
			}
		}

		channel := strings.TrimSpace(item.Network.ShortTitle)
		if channel == "" {
			channel = strings.TrimSpace(item.Network.Title)
		}

		results = append(results, SearchResult{
			PID:       pid,
			Title:     title,
			Subtitle:  subtitle,
			Synopsis:  synopsis,
			ImageURL:  formatBBCImageURL(item.ImageURL, soundsImageRecipe),
			MediaType: "radio",
			Kind:      kind,
			Channel:   channel,
			URL:       itemURL,
		})
	}

	limit := payload.Limit
	if limit <= 0 {
		limit = perPage
	}
	offset := payload.Offset
	hasMore := payload.Total > offset+limit && len(payload.Data) > 0

	return &BrowsePageResult{
		MediaType:  "radio",
		CategoryID: categoryID,
		Page:       page,
		PerPage:    perPage,
		Total:      payload.Total,
		HasMore:    hasMore,
		Results:    results,
	}, nil
}

// --- BBC iPlayer Popular (iBL) response structures ---

type iblPopularResponse struct {
	GroupEpisodes struct {
		Count    int                 `json:"count"`
		Page     int                 `json:"page"`
		PerPage  int                 `json:"per_page"`
		Elements []iblPopularElement `json:"elements"`
	} `json:"group_episodes"`
}

type iblPopularElement struct {
	ID            string `json:"id"`
	TleoID        string `json:"tleo_id"`
	Live          bool   `json:"live"`
	Type          string `json:"type"`
	ProgrammeType string `json:"programme_type"`
	Title         string `json:"title"`
	Subtitle      string `json:"subtitle"`
	Status        string `json:"status"`
	Images        struct {
		Standard            string `json:"standard"`
		Promotional         string `json:"promotional"`
		PromotionalWithLogo string `json:"promotional_with_logo"`
	} `json:"images"`
	Synopses struct {
		Small  string `json:"small"`
		Medium string `json:"medium"`
	} `json:"synopses"`
	Labels struct {
		Category      string `json:"category"`
		Editorial     string `json:"editorial"`
		EditorialInfo string `json:"editorial_info"`
	} `json:"labels"`
	MasterBrand struct {
		Titles struct {
			Small  string `json:"small"`
			Medium string `json:"medium"`
			Large  string `json:"large"`
		} `json:"titles"`
	} `json:"master_brand"`
}

func parsePopularTVResponse(body []byte, page, perPage int) (*BrowsePageResult, error) {
	var payload iblPopularResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("failed to parse iPlayer popular JSON: %w", err)
	}

	ge := payload.GroupEpisodes
	if ge.Page > 0 {
		page = ge.Page
	}
	if ge.PerPage > 0 {
		perPage = ge.PerPage
	}

	seen := make(map[string]bool)
	results := make([]SearchResult, 0, len(ge.Elements))
	for _, el := range ge.Elements {
		if el.Live || strings.EqualFold(el.Type, "live") || strings.EqualFold(el.ProgrammeType, "live") {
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

		badge := strings.TrimSpace(el.Labels.EditorialInfo)
		if badge == "" {
			badge = strings.TrimSpace(el.Labels.Editorial)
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
			Badge:     badge,
			URL:       itemURL,
		})
	}

	hasMore := ge.Count > page*perPage && len(ge.Elements) > 0

	return &BrowsePageResult{
		MediaType:  "tv",
		CategoryID: "popular",
		Page:       page,
		PerPage:    perPage,
		Total:      ge.Count,
		HasMore:    hasMore,
		Results:    results,
	}, nil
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

// FetchBrowseCategories returns the available browse categories for "tv" (iPlayer) or "radio" (Sounds).
func FetchBrowseCategories(mediaType string) ([]BrowseCategory, error) {
	normType, err := normalizeBrowseType(mediaType)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: searchHTTPTimeout}
	if normType == "radio" {
		catURL := fmt.Sprintf("%s/v2/categories?limit=100", strings.TrimRight(rmsAPIBaseURL, "/"))
		body, err := fetchSearchJSON(client, catURL)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch BBC Sounds categories: %w", err)
		}
		return parseSoundsCategoriesResponse(body)
	}

	catURL := fmt.Sprintf("%s/ibl/v1/categories", strings.TrimRight(iblAPIBaseURL, "/"))
	body, err := fetchSearchJSON(client, catURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch iPlayer categories: %w", err)
	}
	return parseIPlayerCategoriesResponse(body)
}

// FetchBrowseCategory fetches a paginated list of on-demand programmes in a category,
// omitting live streams.
func FetchBrowseCategory(mediaType, categoryID string, page, perPage int) (*BrowsePageResult, error) {
	normType, err := normalizeBrowseType(mediaType)
	if err != nil {
		return nil, err
	}

	categoryID = strings.TrimSpace(categoryID)
	if categoryID == "" {
		return nil, errors.New("category ID cannot be empty")
	}

	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = defaultBrowseLimit
	}
	if perPage > maxBrowseLimit {
		perPage = maxBrowseLimit
	}

	client := &http.Client{Timeout: searchHTTPTimeout}

	if normType == "radio" {
		offset := (page - 1) * perPage
		browseURL := fmt.Sprintf("%s/v2/programmes/playable?category=%s&tleoDistinct=true&limit=%d&offset=%d",
			strings.TrimRight(rmsAPIBaseURL, "/"), url.QueryEscape(categoryID), perPage, offset)
		body, err := fetchSearchJSON(client, browseURL)
		if err != nil {
			return nil, fmt.Errorf("failed to browse BBC Sounds category %q: %w", categoryID, err)
		}
		return parseSoundsCategoryProgrammesResponse(body, categoryID, page, perPage)
	}

	if strings.EqualFold(categoryID, "popular") {
		popularURL := fmt.Sprintf("%s/ibl/v1/groups/popular/episodes?page=%d&per_page=%d",
			strings.TrimRight(iblAPIBaseURL, "/"), page, perPage)
		body, err := fetchSearchJSON(client, popularURL)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch popular iPlayer programmes: %w", err)
		}
		return parsePopularTVResponse(body, page, perPage)
	}

	browseURL := fmt.Sprintf("%s/ibl/v1/categories/%s/programmes?page=%d&per_page=%d&sort=recent",
		strings.TrimRight(iblAPIBaseURL, "/"), url.PathEscape(categoryID), page, perPage)
	body, err := fetchSearchJSON(client, browseURL)
	if err != nil {
		return nil, fmt.Errorf("failed to browse iPlayer category %q: %w", categoryID, err)
	}
	return parseIPlayerCategoryProgrammesResponse(body, categoryID, page, perPage)
}
