// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	webSearchDefaultLimit = 5
	webSearchMinLimit     = 1
	webSearchMaxLimit     = 10
	webSearchTimeout      = 15 * time.Second
	webFetchDefaultBytes  = 20000
	webFetchMaxBytes      = 100000
	webFetchTimeout       = 20 * time.Second
	webFetchMaxReadBytes  = 1 << 20
	webFetchUserAgent     = "Mozilla/5.0 (compatible; ZakuraAgent)"
)

var (
	webSearchHTTPClient      = &http.Client{Timeout: webSearchTimeout}
	webFetchHTTPClient       = &http.Client{Timeout: webFetchTimeout}
	webFetchPublicHTTPClient = newPublicWebFetchHTTPClient(
		net.DefaultResolver.LookupIPAddr,
		(&net.Dialer{Timeout: webFetchTimeout, KeepAlive: 30 * time.Second}).DialContext,
	)
	webSearchEngineIDs = []string{"tavily", "serper", "brave", "jina", "bing", "searxng"}

	errWebFetchPrivateAddress = errors.New("fetching private addresses is not allowed")
	webFetchIPv6GlobalPrefix  = netip.MustParsePrefix("2000::/3")
	webFetchNAT64Prefix       = netip.MustParsePrefix("64:ff9b::/96")
	webFetchNonPublicPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2001:2::/48"),
		netip.MustParsePrefix("2001:10::/28"),
		netip.MustParsePrefix("2001:20::/28"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
		netip.MustParsePrefix("fec0::/10"),
	}
)

type webFetchLookupIPAddr func(context.Context, string) ([]net.IPAddr, error)
type webFetchDialContext func(context.Context, string, string) (net.Conn, error)

type webSearchEngine struct {
	ID              string
	APIKey          string
	BaseURL         string
	PlatformManaged bool
}

type webSearchResult struct {
	Title   string
	URL     string
	Snippet string
}

type webFetchBackend struct {
	ID                string
	APIKey            string
	BaseURL           string
	AllowPrivateHosts bool
	PlatformManaged   bool
}

func providerToolEnabled(providers map[string]any, key string, fallback bool) bool {
	cfg, _ := providers[key].(map[string]any)
	if enabled, ok := cfg["enabled"].(bool); ok {
		return enabled
	}
	return fallback
}

func nestedMap(root map[string]any, keys ...string) map[string]any {
	current := root
	for _, key := range keys {
		next, ok := current[key].(map[string]any)
		if !ok {
			return map[string]any{}
		}
		current = next
	}
	return current
}

func mapStringValue(value any) string {
	text, _ := value.(string)
	return text
}

func mapBoolValue(value any) bool {
	flag, _ := value.(bool)
	return flag
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (h *handler) platformServiceEndpoint(ctx context.Context, key string) string {
	var row struct {
		EndpointURL *string `gorm:"column:endpoint_url"`
	}
	if err := h.deps.Gorm.WithContext(ctx).Table("platform_services").Select("endpoint_url").Where("service_key = ?", key).Take(&row).Error; err != nil {
		return ""
	}
	if row.EndpointURL == nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(*row.EndpointURL), "/")
}

type webEntrySlot struct {
	apiKey      string
	baseURL     string
	usePlatform bool
	extra       map[string]any
}

func extractWebEntrySlots(entry map[string]any) ([]webEntrySlot, bool) {
	raw, exists := entry["slots"]
	if !exists || raw == nil {
		return nil, false
	}
	parseSlotMap := func(m map[string]any) (webEntrySlot, bool) {
		if enabled, ok := m["enabled"].(bool); ok && !enabled {
			return webEntrySlot{}, false
		}
		extra := nestedMap(m, "extra")
		base := firstNonEmpty(mapStringValue(m["baseUrl"]), mapStringValue(extra["baseUrl"]), mapStringValue(extra["endpoint"]))
		return webEntrySlot{
			apiKey:      strings.TrimSpace(mapStringValue(m["apiKey"])),
			baseURL:     strings.TrimSuffix(strings.TrimSpace(base), "/"),
			usePlatform: mapBoolValue(m["usePlatform"]),
			extra:       extra,
		}, true
	}
	var slots []webEntrySlot
	switch list := raw.(type) {
	case []any:
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				if slot, active := parseSlotMap(m); active {
					slots = append(slots, slot)
				}
			}
		}
		return slots, true
	case []map[string]any:
		for _, m := range list {
			if slot, active := parseSlotMap(m); active {
				slots = append(slots, slot)
			}
		}
		return slots, true
	}
	return nil, false
}

func webSearchEngineFromEntry(h *handler, ctx context.Context, id string, entry map[string]any) (webSearchEngine, bool) {
	if enabled, ok := entry["enabled"].(bool); ok && !enabled {
		return webSearchEngine{}, false
	}
	engine := webSearchEngine{
		ID:      id,
		APIKey:  strings.TrimSpace(mapStringValue(entry["apiKey"])),
		BaseURL: strings.TrimSuffix(strings.TrimSpace(mapStringValue(entry["baseUrl"])), "/"),
	}
	slots, hasSlots := extractWebEntrySlots(entry)
	switch id {
	case "tavily", "serper", "brave", "bing":
		if engine.APIKey == "" {
			for _, slot := range slots {
				if slot.apiKey != "" {
					engine.APIKey = slot.apiKey
					if engine.BaseURL == "" {
						engine.BaseURL = slot.baseURL
					}
					break
				}
			}
		}
		if engine.APIKey == "" {
			return webSearchEngine{}, false
		}
	case "jina":
		if engine.APIKey == "" && engine.BaseURL == "" && len(slots) > 0 {
			chosen := slots[0]
			for _, slot := range slots {
				if slot.apiKey != "" || slot.baseURL != "" {
					chosen = slot
					break
				}
			}
			engine.APIKey = chosen.apiKey
			engine.BaseURL = chosen.baseURL
		}
		if hasSlots && len(slots) == 0 && !mapBoolValue(entry["enabled"]) && engine.APIKey == "" && engine.BaseURL == "" {
			return webSearchEngine{}, false
		}
	case "searxng":
		if engine.BaseURL == "" {
			for _, slot := range slots {
				if slot.baseURL != "" {
					engine.BaseURL = slot.baseURL
					if engine.APIKey == "" {
						engine.APIKey = slot.apiKey
					}
					break
				}
				if slot.usePlatform && h != nil {
					if ep := h.platformServiceEndpoint(ctx, "searxng"); ep != "" {
						engine.BaseURL = ep
						engine.PlatformManaged = true
						break
					}
				}
			}
		}
		if engine.BaseURL == "" && h != nil {
			if ep := h.platformServiceEndpoint(ctx, "searxng"); ep != "" {
				engine.BaseURL = ep
				engine.PlatformManaged = true
			}
		}
		if engine.BaseURL == "" {
			return webSearchEngine{}, false
		}
	default:
		return webSearchEngine{}, false
	}
	return engine, true
}

func (h *handler) webSearchConfig(ctx context.Context, tenant, agent string) (webSearchEngine, error) {
	record, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return webSearchEngine{}, err
	}
	config, err := h.effectiveWeb(ctx, tenant, record.SpaceID, agent)
	if err != nil {
		return webSearchEngine{}, err
	}
	return config.search, config.searchErr
}

func (h *handler) webFetchConfig(ctx context.Context, tenant, agent string) (webFetchBackend, error) {
	record, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return webFetchBackend{}, err
	}
	config, err := h.effectiveWeb(ctx, tenant, record.SpaceID, agent)
	if err != nil {
		return webFetchBackend{}, err
	}
	return config.fetch, config.fetchErr
}

func (h *handler) runWebSearch(ctx context.Context, tenant, agent string, args json.RawMessage) (json.RawMessage, error) {
	parsed := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parsed); err != nil {
			return nil, fmt.Errorf("invalid tool arguments: %w", err)
		}
	}
	query := strings.TrimSpace(builtinStringArg(parsed, "query"))
	if query == "" {
		return nil, errors.New("query is required")
	}
	limit := builtinIntArg(parsed, "limit", webSearchDefaultLimit)
	if limit < webSearchMinLimit {
		limit = webSearchMinLimit
	}
	if limit > webSearchMaxLimit {
		limit = webSearchMaxLimit
	}
	engine, err := h.webSearchConfig(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	results, err := h.executeWebSearch(ctx, engine, query, limit)
	if err != nil {
		return nil, err
	}
	text, _ := h.truncateToolText(ctx, tenant, agent, formatWebSearchResults(results), "websearch")
	return json.RawMessage(text), nil
}

func formatWebSearchResults(results []webSearchResult) string {
	if len(results) == 0 {
		return "No results found."
	}
	var b strings.Builder
	for _, result := range results {
		b.WriteString("- " + result.Title + "\n")
		b.WriteString("  " + result.URL + "\n")
		if snippet := strings.TrimSpace(result.Snippet); snippet != "" {
			b.WriteString("  " + snippet + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (h *handler) executeWebSearch(ctx context.Context, engine webSearchEngine, query string, limit int) ([]webSearchResult, error) {
	switch engine.ID {
	case "tavily":
		return h.webSearchTavily(ctx, engine, query, limit)
	case "serper":
		return h.webSearchSerper(ctx, engine, query, limit)
	case "brave":
		return h.webSearchBrave(ctx, engine, query, limit)
	case "jina":
		return h.webSearchJina(ctx, engine, query, limit)
	case "bing":
		return h.webSearchBing(ctx, engine, query, limit)
	case "searxng":
		return h.webSearchSearxng(ctx, engine, query, limit)
	}
	return nil, fmt.Errorf("web search engine %s is not supported", engine.ID)
}

func (h *handler) webProviderHTTPClient(platformManaged bool, timeout time.Duration) *http.Client {
	var base *http.Client
	if platformManaged {
		base = newProviderHTTPClient(true)
	} else if h != nil && h.service != nil && h.service.gateway != nil {
		base = h.service.gateway.providerHTTPClient()
	} else {
		base = newProviderHTTPClient(h != nil && h.deps != nil && h.deps.AllowPrivateProviders())
	}
	clone := *base
	clone.Timeout = timeout
	return &clone
}

func (h *handler) validateWebOutboundEndpoint(baseURL, endpoint string, platformManaged bool) (string, error) {
	if platformManaged {
		if _, err := serviceURL(baseURL, ""); err != nil {
			return "", err
		}
		u, err := url.Parse(endpoint)
		if err != nil {
			return "", err
		}
		if err := validateProviderURL(u, true); err != nil {
			return "", err
		}
		return u.String(), nil
	}
	if _, err := h.providerURL(baseURL, ""); err != nil {
		return "", err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	allowPrivate := false
	if h != nil && h.service != nil && h.service.gateway != nil {
		allowPrivate = h.service.gateway.allowPrivate
	} else if h != nil && h.deps != nil {
		allowPrivate = h.deps.AllowPrivateProviders()
	}
	if err := validateProviderURL(u, allowPrivate); err != nil {
		return "", err
	}
	return u.String(), nil
}

func (h *handler) webSearchRequest(ctx context.Context, method, baseURL, endpoint string, platformManaged bool, body any, headers map[string]string) ([]byte, int, error) {
	safeEndpoint, err := h.validateWebOutboundEndpoint(baseURL, endpoint, platformManaged)
	if err != nil {
		return nil, 0, err
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, safeEndpoint, reader)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := h.webProviderHTTPClient(platformManaged, webSearchTimeout).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, webFetchMaxReadBytes))
	return raw, resp.StatusCode, err
}

func webSearchStatusError(engine webSearchEngine, status int) error {
	return fmt.Errorf("web search engine %s failed: HTTP %d", engine.ID, status)
}

func (h *handler) webSearchTavily(ctx context.Context, engine webSearchEngine, query string, limit int) ([]webSearchResult, error) {
	base := engine.BaseURL
	if base == "" {
		base = "https://api.tavily.com"
	}
	raw, status, err := h.webSearchRequest(ctx, http.MethodPost, base, strings.TrimSuffix(base, "/")+"/search", engine.PlatformManaged, map[string]any{"api_key": engine.APIKey, "query": query, "max_results": limit}, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, webSearchStatusError(engine, status)
	}
	var out struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]webSearchResult, 0, len(out.Results))
	for _, item := range out.Results {
		results = append(results, webSearchResult{Title: item.Title, URL: item.URL, Snippet: item.Content})
	}
	return results, nil
}

func (h *handler) webSearchSerper(ctx context.Context, engine webSearchEngine, query string, limit int) ([]webSearchResult, error) {
	base := engine.BaseURL
	if base == "" {
		base = "https://google.serper.dev"
	}
	raw, status, err := h.webSearchRequest(ctx, http.MethodPost, base, strings.TrimSuffix(base, "/")+"/search", engine.PlatformManaged, map[string]any{"q": query, "num": limit}, map[string]string{"X-API-KEY": engine.APIKey})
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, webSearchStatusError(engine, status)
	}
	var out struct {
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"organic"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]webSearchResult, 0, len(out.Organic))
	for _, item := range out.Organic {
		results = append(results, webSearchResult{Title: item.Title, URL: item.Link, Snippet: item.Snippet})
	}
	return results, nil
}

func (h *handler) webSearchBrave(ctx context.Context, engine webSearchEngine, query string, limit int) ([]webSearchResult, error) {
	base := engine.BaseURL
	if base == "" {
		base = "https://api.search.brave.com"
	}
	params := url.Values{"q": {query}, "count": {strconv.Itoa(limit)}}
	raw, status, err := h.webSearchRequest(ctx, http.MethodGet, base, strings.TrimSuffix(base, "/")+"/res/v1/web/search?"+params.Encode(), engine.PlatformManaged, nil, map[string]string{"X-Subscription-Token": engine.APIKey})
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, webSearchStatusError(engine, status)
	}
	var out struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]webSearchResult, 0, len(out.Web.Results))
	for _, item := range out.Web.Results {
		results = append(results, webSearchResult{Title: item.Title, URL: item.URL, Snippet: item.Description})
	}
	return results, nil
}

func (h *handler) webSearchJina(ctx context.Context, engine webSearchEngine, query string, limit int) ([]webSearchResult, error) {
	base := engine.BaseURL
	if base == "" {
		base = "https://s.jina.ai"
	}
	var headers map[string]string
	if engine.APIKey != "" {
		headers = map[string]string{"Authorization": "Bearer " + engine.APIKey}
	}
	raw, status, err := h.webSearchRequest(ctx, http.MethodGet, base, strings.TrimSuffix(base, "/")+"/"+url.PathEscape(query), engine.PlatformManaged, nil, headers)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, webSearchStatusError(engine, status)
	}
	var out struct {
		Data []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, nil
	}
	results := make([]webSearchResult, 0, len(out.Data))
	for _, item := range out.Data {
		if len(results) >= limit {
			break
		}
		results = append(results, webSearchResult{Title: item.Title, URL: item.URL, Snippet: item.Content})
	}
	return results, nil
}

func (h *handler) webSearchSearxng(ctx context.Context, engine webSearchEngine, query string, limit int) ([]webSearchResult, error) {
	params := url.Values{"q": {query}, "format": {"json"}}
	raw, status, err := h.webSearchRequest(ctx, http.MethodGet, engine.BaseURL, strings.TrimSuffix(engine.BaseURL, "/")+"/search?"+params.Encode(), engine.PlatformManaged, nil, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, webSearchStatusError(engine, status)
	}
	var out struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
			Snippet string `json:"snippet"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]webSearchResult, 0, len(out.Results))
	for _, item := range out.Results {
		snippet := item.Content
		if strings.TrimSpace(snippet) == "" {
			snippet = item.Snippet
		}
		results = append(results, webSearchResult{Title: item.Title, URL: item.URL, Snippet: snippet})
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}

type webSearchRSS struct {
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
		} `xml:"item"`
	} `xml:"channel"`
}

func (h *handler) webSearchBing(ctx context.Context, engine webSearchEngine, query string, limit int) ([]webSearchResult, error) {
	base := engine.BaseURL
	if base == "" {
		base = "https://www.bing.com"
	}
	params := url.Values{"q": {query}, "format": {"rss"}}
	raw, status, err := h.webSearchRequest(ctx, http.MethodGet, base, strings.TrimSuffix(base, "/")+"/search?"+params.Encode(), engine.PlatformManaged, nil, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, webSearchStatusError(engine, status)
	}
	var feed webSearchRSS
	if err := xml.Unmarshal(raw, &feed); err != nil {
		return nil, nil
	}
	results := make([]webSearchResult, 0, len(feed.Channel.Items))
	for _, item := range feed.Channel.Items {
		if len(results) >= limit {
			break
		}
		results = append(results, webSearchResult{Title: item.Title, URL: item.Link, Snippet: item.Description})
	}
	return results, nil
}

func (h *handler) runWebFetch(ctx context.Context, tenant, agent string, args json.RawMessage) (json.RawMessage, error) {
	parsed := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &parsed); err != nil {
			return nil, fmt.Errorf("invalid tool arguments: %w", err)
		}
	}
	rawURL := strings.TrimSpace(builtinStringArg(parsed, "url"))
	if rawURL == "" {
		return nil, errors.New("url is required")
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil || parsedURL.Host == "" {
		return nil, errors.New("invalid URL: must include http:// or https://")
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return nil, fmt.Errorf("invalid URL protocol: %s (must be http or https)", parsedURL.Scheme)
	}
	maxBytes := builtinIntArg(parsed, "max_bytes", webFetchDefaultBytes)
	if maxBytes < 1 {
		maxBytes = webFetchDefaultBytes
	}
	if maxBytes > webFetchMaxBytes {
		maxBytes = webFetchMaxBytes
	}
	backend, err := h.webFetchConfig(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	var content string
	switch backend.ID {
	case "native":
		content, err = fetchNative(ctx, parsedURL, maxBytes, backend.AllowPrivateHosts)
	case "jina-reader":
		content, err = h.fetchJinaReader(ctx, backend, rawURL)
	case "firecrawl":
		content, err = h.fetchFirecrawl(ctx, backend, rawURL)
	case "crawl4ai":
		content, err = h.fetchCrawl4AI(ctx, backend, rawURL)
	}
	if err != nil {
		return nil, err
	}
	text, _ := h.truncateToolText(ctx, tenant, agent, "# Content from "+rawURL+"\n\n"+content, "webfetch")
	return json.RawMessage(text), nil
}

func publicWebFetchIP(ip net.IP) bool {
	address, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() {
		return false
	}
	if webFetchNAT64Prefix.Contains(address) {
		bytes := address.As16()
		return publicWebFetchIP(net.IPv4(bytes[12], bytes[13], bytes[14], bytes[15]))
	}
	if address.Is6() && !webFetchIPv6GlobalPrefix.Contains(address) {
		return false
	}
	for _, prefix := range webFetchNonPublicPrefixes {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

func resolvePublicWebFetchHost(ctx context.Context, host string, lookup webFetchLookupIPAddr) ([]net.IPAddr, error) {
	name := strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]")), ".")
	if name == "" || name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return nil, errWebFetchPrivateAddress
	}
	if ip := net.ParseIP(name); ip != nil {
		if !publicWebFetchIP(ip) {
			return nil, errWebFetchPrivateAddress
		}
		return []net.IPAddr{{IP: ip}}, nil
	}
	addresses, err := lookup(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("resolving web fetch host %q: %w", name, err)
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("web fetch host %q did not resolve to an address", name)
	}
	for _, address := range addresses {
		if !publicWebFetchIP(address.IP) {
			return nil, errWebFetchPrivateAddress
		}
	}
	return addresses, nil
}

func newPublicWebFetchDialContext(lookup webFetchLookupIPAddr, dial webFetchDialContext) webFetchDialContext {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("invalid web fetch address: %w", err)
		}
		addresses, err := resolvePublicWebFetchHost(ctx, host, lookup)
		if err != nil {
			return nil, err
		}
		var dialErr error
		for _, resolved := range addresses {
			connection, err := dial(ctx, network, net.JoinHostPort(resolved.IP.String(), port))
			if err == nil {
				return connection, nil
			}
			dialErr = err
		}
		return nil, dialErr
	}
}

func newPublicWebFetchHTTPClient(lookup webFetchLookupIPAddr, dial webFetchDialContext) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.Dial = nil
	transport.DialContext = newPublicWebFetchDialContext(lookup, dial)
	transport.DialTLS = nil
	transport.DialTLSContext = nil
	return &http.Client{
		Transport: transport,
		Timeout:   webFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			_, err := resolvePublicWebFetchHost(req.Context(), req.URL.Hostname(), lookup)
			return err
		},
	}
}

var (
	htmlScriptRE    = regexp.MustCompile(`(?is)<script[^>]*>.*?</script\s*>`)
	htmlStyleRE     = regexp.MustCompile(`(?is)<style[^>]*>.*?</style\s*>`)
	htmlCommentRE   = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlBreakRE     = regexp.MustCompile(`(?i)<\s*(?:br|/p|/div|/li|/tr|/h[1-6]|/section|/article|/table|/ul|/ol)\s*/?>`)
	htmlTagRE       = regexp.MustCompile(`(?s)<[^>]*>`)
	htmlSpaceRE     = regexp.MustCompile(`[ \t\f\v]+`)
	htmlBlankLineRE = regexp.MustCompile(`\n{3,}`)
)

func htmlToText(input string) string {
	text := htmlScriptRE.ReplaceAllString(input, " ")
	text = htmlStyleRE.ReplaceAllString(text, " ")
	text = htmlCommentRE.ReplaceAllString(text, "")
	text = htmlBreakRE.ReplaceAllString(text, "\n")
	text = htmlTagRE.ReplaceAllString(text, "")
	text = html.UnescapeString(text)
	text = htmlSpaceRE.ReplaceAllString(text, " ")
	text = htmlBlankLineRE.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

func fetchNative(ctx context.Context, target *url.URL, maxBytes int, allowPrivateHosts bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", webFetchUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.5")
	client := webFetchPublicHTTPClient
	if allowPrivateHosts {
		privateClient := *newProviderHTTPClient(true)
		privateClient.Timeout = webFetchTimeout
		client = &privateClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("web fetch failed: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, webFetchMaxReadBytes))
	if err != nil {
		return "", err
	}
	text := htmlToText(string(raw))
	if len(text) > maxBytes {
		text = text[:maxBytes]
	}
	return text, nil
}

func (h *handler) webFetchRequest(ctx context.Context, method, baseURL, endpoint string, platformManaged bool, body any, headers map[string]string) ([]byte, int, error) {
	safeEndpoint, err := h.validateWebOutboundEndpoint(baseURL, endpoint, platformManaged)
	if err != nil {
		return nil, 0, err
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, safeEndpoint, reader)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := h.webProviderHTTPClient(platformManaged, webFetchTimeout).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, webFetchMaxReadBytes))
	return raw, resp.StatusCode, err
}

func webFetchBackendError(backend webFetchBackend, status int) error {
	return fmt.Errorf("web fetch backend %s failed: HTTP %d", backend.ID, status)
}

func (h *handler) fetchJinaReader(ctx context.Context, backend webFetchBackend, rawURL string) (string, error) {
	base := backend.BaseURL
	if base == "" {
		base = "https://r.jina.ai"
	}
	headers := map[string]string{"Accept": "text/plain"}
	if backend.APIKey != "" {
		headers["Authorization"] = "Bearer " + backend.APIKey
	}
	raw, status, err := h.webFetchRequest(ctx, http.MethodGet, base, strings.TrimSuffix(base, "/")+"/r/"+rawURL, backend.PlatformManaged, nil, headers)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", webFetchBackendError(backend, status)
	}
	return string(raw), nil
}

func (h *handler) fetchFirecrawl(ctx context.Context, backend webFetchBackend, rawURL string) (string, error) {
	base := backend.BaseURL
	if base == "" {
		base = "https://api.firecrawl.dev"
	}
	headers := map[string]string{}
	if backend.APIKey != "" {
		headers["Authorization"] = "Bearer " + backend.APIKey
	}
	raw, status, err := h.webFetchRequest(ctx, http.MethodPost, base, strings.TrimSuffix(base, "/")+"/v1/scrape", backend.PlatformManaged, map[string]any{"url": rawURL, "formats": []string{"markdown"}}, headers)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", webFetchBackendError(backend, status)
	}
	var out struct {
		Data struct {
			Markdown string `json:"markdown"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.Data.Markdown, nil
}

func (h *handler) fetchCrawl4AI(ctx context.Context, backend webFetchBackend, rawURL string) (string, error) {
	raw, status, err := h.webFetchRequest(ctx, http.MethodPost, backend.BaseURL, strings.TrimSuffix(backend.BaseURL, "/")+"/markdown", backend.PlatformManaged, map[string]any{"url": rawURL}, nil)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", webFetchBackendError(backend, status)
	}
	var out struct {
		Markdown string `json:"markdown"`
		Results  []struct {
			Markdown string `json:"markdown"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if out.Markdown != "" {
		return out.Markdown, nil
	}
	if len(out.Results) > 0 {
		return out.Results[0].Markdown, nil
	}
	return "", nil
}
