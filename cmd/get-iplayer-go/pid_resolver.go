package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// REGEX_PID matches the standard 8+ character alphanumeric PID format used by BBC.
// Excludes vowels 'a', 'e', 'i', 'o', 'u' to avoid accidental words?
// Perl regex: qr/^[b-df-hj-np-tv-z0-9]{8,}$/;
var pidRegex = regexp.MustCompile(`^[b-df-hj-np-tv-z0-9]{8,}$`)

// ResolvePID extracts a PID from a raw string or URL.
func ResolvePID(input string) (string, error) {
	input = strings.TrimSpace(input)

	// If the input itself is a PID, return it.
	if pidRegex.MatchString(input) {
		return input, nil
	}

	// If it looks like a URL, parse it.
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		u, err := url.Parse(input)
		if err != nil {
			return "", err
		}

		// Split path into segments
		segments := strings.Split(u.Path, "/")

		// Find the *last* segment that matches the PID regex
		var foundPID string
		for _, segment := range segments {
			if pidRegex.MatchString(segment) {
				foundPID = segment
			}
		}

		if foundPID != "" {
			return foundPID, nil
		}
	}

	return "", errors.New("no valid PID found in input")
}

// IsSeriesURL checks if a URL is a valid BBC iPlayer episodes/series URL.
func IsSeriesURL(input string) bool {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		u, err := url.Parse(input)
		if err == nil {
			return strings.Contains(u.Path, "/iplayer/episodes/")
		}
	}
	return false
}

// SeriesEpisode represents a single episode in a series.
type SeriesEpisode struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Synopsis string `json:"synopsis"`
	ImageURL string `json:"image_url"`
}

// SeriesSlice represents a selectable season/slice on an iPlayer brand page.
type SeriesSlice struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// SeriesResult contains the discovered episodes and optional season metadata
// for a BBC brand or series.
type SeriesResult struct {
	Title          string          `json:"title,omitempty"`
	BaseURL        string          `json:"base_url,omitempty"`
	CurrentSliceID string          `json:"current_slice_id,omitempty"`
	Slices         []SeriesSlice   `json:"slices,omitempty"`
	Episodes       []SeriesEpisode `json:"episodes"`
}

const maxSeriesPages = 10

var (
	ldJSONScriptRegex = regexp.MustCompile(`(?is)<script[^>]*type="application/ld\+json"[^>]*>\s*(.*?)\s*</script>`)
	relNextTagRegex   = regexp.MustCompile(`(?is)<(?:a|link)\b[^>]*\brel=["']next["'][^>]*>`)
	hrefAttrRegex     = regexp.MustCompile(`(?i)\bhref=["']([^"']+)["']`)
)

func isEpisodeSliceID(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "", "more-like-this", "trailers", "clips", "extras":
		return false
	default:
		return true
	}
}

func canonicalSeriesBaseURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func extractReduxStateJSON(html string) (string, error) {
	prefix := "window.__IPLAYER_REDUX_STATE__ = "
	idx := strings.Index(html, prefix)
	if idx == -1 {
		return "", errors.New("could not find Redux state in page")
	}

	startIdx := idx + len(prefix)
	endIdx := strings.Index(html[startIdx:], ";</script>")
	if endIdx == -1 {
		return "", errors.New("could not find end of Redux state")
	}

	return html[startIdx : startIdx+endIdx], nil
}

func extractSeriesResultFromState(state map[string]interface{}, pageURL string) (*SeriesResult, error) {
	entitiesNode, ok := state["entities"].(map[string]interface{})
	if !ok {
		return nil, errors.New("no entities data found in Redux state")
	}

	resultsNode, ok := entitiesNode["results"].([]interface{})
	if !ok {
		return nil, errors.New("no results array found in entities node")
	}

	var episodes []SeriesEpisode
	for _, resultItem := range resultsNode {
		resultMap, ok := resultItem.(map[string]interface{})
		if !ok {
			continue
		}

		epMap, ok := resultMap["episode"].(map[string]interface{})
		if !ok {
			continue
		}

		pid, ok := epMap["id"].(string)
		if !ok || pid == "" {
			continue
		}

		ep := SeriesEpisode{ID: pid}

		if titleNode, ok := epMap["title"].(map[string]interface{}); ok {
			if defTitle, ok := titleNode["default"].(string); ok {
				ep.Title = defTitle
			}
		}

		if subtitleNode, ok := epMap["subtitle"].(map[string]interface{}); ok {
			if defSubtitle, ok := subtitleNode["default"].(string); ok {
				ep.Subtitle = defSubtitle
			} else if sliceSubtitle, ok := subtitleNode["slice"].(string); ok {
				ep.Subtitle = sliceSubtitle
			}
		}

		if synopsisNode, ok := epMap["synopsis"].(map[string]interface{}); ok {
			if smallSynopsis, ok := synopsisNode["small"].(string); ok {
				ep.Synopsis = smallSynopsis
			}
		}

		if imageNode, ok := epMap["image"].(map[string]interface{}); ok {
			if defImage, ok := imageNode["default"].(string); ok {
				// Replace {recipe} with a standard size e.g. 640x360
				ep.ImageURL = strings.ReplaceAll(defImage, "{recipe}", "640x360")
			}
		}

		episodes = append(episodes, ep)
	}

	if len(episodes) == 0 {
		return nil, errors.New("no episodes extracted from Redux state")
	}

	res := &SeriesResult{
		BaseURL:  canonicalSeriesBaseURL(pageURL),
		Episodes: episodes,
	}

	if headerNode, ok := state["header"].(map[string]interface{}); ok {
		res.Title = payloadString(headerNode, "title")
		res.CurrentSliceID = payloadString(headerNode, "currentSliceId")

		if rawSlices, ok := headerNode["availableSlices"].([]interface{}); ok {
			for _, rawSlice := range rawSlices {
				sliceMap, ok := rawSlice.(map[string]interface{})
				if !ok {
					continue
				}
				id := payloadString(sliceMap, "id")
				title := payloadString(sliceMap, "title")
				if !isEpisodeSliceID(id) || title == "" {
					continue
				}
				res.Slices = append(res.Slices, SeriesSlice{
					ID:    id,
					Title: title,
				})
			}
		}
	}

	return res, nil
}

func payloadString(payload map[string]interface{}, key string) string {
	if value, ok := payload[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func extractSchemaSeriesEpisodes(html string) (*SeriesResult, error) {
	matches := ldJSONScriptRegex.FindAllStringSubmatch(html, -1)
	if len(matches) == 0 {
		return nil, errors.New("could not find schema JSON in page")
	}

	for _, match := range matches {
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(match[1]), &payload); err != nil {
			continue
		}

		rawEpisodes, ok := payload["episode"].([]interface{})
		if !ok || len(rawEpisodes) == 0 {
			continue
		}

		seriesName := payloadString(payload, "name")
		var episodes []SeriesEpisode
		for _, rawEpisode := range rawEpisodes {
			epMap, ok := rawEpisode.(map[string]interface{})
			if !ok {
				continue
			}

			pid := payloadString(epMap, "identifier")
			if pid == "" {
				continue
			}

			ep := SeriesEpisode{
				ID:       pid,
				Title:    payloadString(epMap, "name"),
				Synopsis: payloadString(epMap, "description"),
				ImageURL: payloadString(epMap, "image"),
			}

			if episodeNum, ok := epMap["episodeNumber"].(float64); ok && episodeNum > 0 {
				epLabel := fmt.Sprintf("Episode %d", int(episodeNum))
				if !strings.EqualFold(ep.Title, epLabel) {
					ep.Subtitle = epLabel
				} else if seriesName != "" {
					ep.Subtitle = seriesName
				}
			} else if seriesName != "" && !strings.EqualFold(ep.Title, seriesName) {
				ep.Subtitle = seriesName
			}

			episodes = append(episodes, ep)
		}

		if len(episodes) > 0 {
			return &SeriesResult{
				Title:    seriesName,
				Episodes: episodes,
			}, nil
		}
	}

	return nil, errors.New("no episodes extracted from schema JSON")
}

func extractNextPageURL(html, currentURL string) string {
	tag := relNextTagRegex.FindString(html)
	if tag == "" {
		return ""
	}
	hrefMatch := hrefAttrRegex.FindStringSubmatch(tag)
	if len(hrefMatch) < 2 {
		return ""
	}
	href := strings.ReplaceAll(strings.TrimSpace(hrefMatch[1]), "&amp;", "&")
	if href == "" {
		return ""
	}
	base, err := url.Parse(currentURL)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(href)
	if err != nil {
		return ""
	}
	nextURL := base.ResolveReference(ref).String()
	if nextURL == currentURL {
		return ""
	}
	return nextURL
}

func fetchPageHTML(client *http.Client, targetURL string) (html string, finalURL string, err error) {
	userAgent := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/58.0.3029.81 Safari/537.36"

	req, err := http.NewRequest("GET", targetURL, nil)
	if err != nil {
		return "", "", fmt.Errorf("failed to create request: %v", err)
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("failed to fetch series page: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("series page request failed with status: %d", resp.StatusCode)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", fmt.Errorf("failed to read response body: %v", err)
	}

	resolvedURL := targetURL
	if resp.Request != nil && resp.Request.URL != nil {
		resolvedURL = resp.Request.URL.String()
	}

	return string(bodyBytes), resolvedURL, nil
}

// FetchSeriesResult fetches a BBC series/brand page and parses available episodes
// (and season slices when available via iPlayer Redux state).
// Supports both iPlayer Redux state and /programmes JSON-LD pages with rel="next" pagination.
func FetchSeriesResult(seriesURL string) (*SeriesResult, error) {
	client := &http.Client{Timeout: 10 * time.Second}

	html, finalURL, err := fetchPageHTML(client, seriesURL)
	if err != nil {
		return nil, err
	}

	// Prefer iPlayer Redux state when present: it includes richer subtitles and Season Explorer slices.
	if jsonStr, reduxErr := extractReduxStateJSON(html); reduxErr == nil {
		var state map[string]interface{}
		if unmarshalErr := json.Unmarshal([]byte(jsonStr), &state); unmarshalErr == nil {
			if res, stateErr := extractSeriesResultFromState(state, finalURL); stateErr == nil {
				return res, nil
			}
		}
	}

	// Fall back to schema.org JSON-LD (e.g. /programmes/<pid>/episodes/player?page=N),
	// following rel="next" links up to maxSeriesPages.
	firstPage, err := extractSchemaSeriesEpisodes(html)
	if err != nil {
		return nil, errors.New("could not extract episodes from page data")
	}

	seen := make(map[string]bool, len(firstPage.Episodes))
	deduped := make([]SeriesEpisode, 0, len(firstPage.Episodes))
	for _, ep := range firstPage.Episodes {
		if !seen[ep.ID] {
			seen[ep.ID] = true
			deduped = append(deduped, ep)
		}
	}

	nextURL := extractNextPageURL(html, finalURL)
	for page := 2; page <= maxSeriesPages && nextURL != ""; page++ {
		pageHTML, pageFinalURL, pageErr := fetchPageHTML(client, nextURL)
		if pageErr != nil {
			break
		}
		pageRes, parseErr := extractSchemaSeriesEpisodes(pageHTML)
		if parseErr != nil || len(pageRes.Episodes) == 0 {
			break
		}
		added := 0
		for _, ep := range pageRes.Episodes {
			if !seen[ep.ID] {
				seen[ep.ID] = true
				deduped = append(deduped, ep)
				added++
			}
		}
		if added == 0 {
			break
		}
		nextURL = extractNextPageURL(pageHTML, pageFinalURL)
	}

	firstPage.Episodes = deduped
	return firstPage, nil
}

// FetchSeriesEpisodes fetches the available episodes for a series URL.
func FetchSeriesEpisodes(seriesURL string) ([]SeriesEpisode, error) {
	res, err := FetchSeriesResult(seriesURL)
	if err != nil {
		return nil, err
	}
	return res.Episodes, nil
}

func seriesURLCandidates(pid, pidType string) []string {
	iplayerURL := fmt.Sprintf("https://www.bbc.co.uk/iplayer/episodes/%s", pid)
	programmesPlayerURL := fmt.Sprintf("https://www.bbc.co.uk/programmes/%s/episodes/player?page=1", pid)

	if pidType == "series" {
		// Individual TV series PIDs redirect /iplayer/episodes/<pid> to a non-Redux page,
		// whereas /programmes/<pid>/episodes/player exposes the season's episodes in JSON-LD.
		return []string{programmesPlayerURL, iplayerURL}
	}

	// Brand PIDs get richer Redux metadata + Season Explorer slices from /iplayer/episodes/<pid>,
	// falling back to /programmes/<pid>/episodes/player if Redux is unavailable.
	return []string{iplayerURL, programmesPlayerURL}
}

// FetchSeriesByPID resolves a brand or series PID to its episodes (and season slices if available).
func FetchSeriesByPID(pid, pidType string) (*SeriesResult, error) {
	var errs []string
	for _, candidate := range seriesURLCandidates(pid, pidType) {
		res, err := FetchSeriesResult(candidate)
		if err == nil && len(res.Episodes) > 0 {
			return res, nil
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", candidate, err))
		}
	}

	if len(errs) == 0 {
		return nil, fmt.Errorf("no episodes found for %s %s", pidType, pid)
	}
	return nil, fmt.Errorf("failed to fetch episodes for %s (%s)", pid, strings.Join(errs, "; "))
}

// TryFetchSeries checks whether input is a series/brand URL or PID and fetches its episodes.
// For single-episode inputs it returns isSeries=false along with the resolved PID and
// already-fetched programme info so callers avoid a second /programmes/<pid>.json lookup.
func TryFetchSeries(input string) (series *SeriesResult, isSeries bool, pid string, pidType string, metadata *ProgrammeMetadata, err error) {
	if IsSeriesURL(input) {
		res, fetchErr := FetchSeriesResult(input)
		return res, true, "", "", nil, fetchErr
	}

	pid, err = ResolvePID(input)
	if err != nil {
		return nil, false, "", "", nil, err
	}

	pidType, metadata, err = FetchProgrammeInfo(pid)
	if err != nil {
		return nil, false, pid, "", nil, err
	}

	if pidType == "brand" || pidType == "series" {
		res, fetchErr := FetchSeriesByPID(pid, pidType)
		if fetchErr == nil && metadata != nil {
			show := strings.TrimSpace(metadata.ShowName)
			switch {
			case res.Title == "" && show != "":
				res.Title = show
			case res.Title == "" && metadata.EpisodeTitle != "":
				res.Title = metadata.EpisodeTitle
			case show != "" && !strings.Contains(strings.ToLower(res.Title), strings.ToLower(show)):
				res.Title = fmt.Sprintf("%s — %s", show, res.Title)
			}
		}
		return res, true, pid, pidType, metadata, fetchErr
	}

	return nil, false, pid, pidType, metadata, nil
}
