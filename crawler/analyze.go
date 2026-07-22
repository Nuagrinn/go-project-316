package crawler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	nethtml "golang.org/x/net/html"
)

const (
	statusOK          = "ok"
	statusError       = "error"
	defaultRetryDelay = 10 * time.Millisecond
)

// Options describes crawler launch parameters.
type Options struct {
	URL   string
	Depth int
	// Retries is the maximum number of extra attempts for temporary failures.
	Retries     int
	Delay       time.Duration
	Timeout     time.Duration
	RPS         int
	UserAgent   string
	Concurrency int
	IndentJSON  bool
	HTTPClient  *http.Client
	Now         func() time.Time
}

type report struct {
	RootURL     string       `json:"root_url"`
	Depth       int          `json:"depth"`
	GeneratedAt string       `json:"generated_at"`
	Pages       []pageReport `json:"pages"`
}

type pageReport struct {
	URL          string        `json:"url"`
	Depth        int           `json:"depth"`
	HTTPStatus   int           `json:"http_status"`
	Status       string        `json:"status"`
	Error        string        `json:"error,omitempty"`
	SEO          seoReport     `json:"seo"`
	BrokenLinks  []brokenLink  `json:"broken_links"`
	Assets       []assetReport `json:"assets"`
	DiscoveredAt string        `json:"discovered_at"`
}

type seoReport struct {
	HasTitle       bool   `json:"has_title"`
	Title          string `json:"title"`
	HasDescription bool   `json:"has_description"`
	Description    string `json:"description"`
	HasH1          bool   `json:"has_h1"`
}

type brokenLink struct {
	URL        string `json:"url"`
	StatusCode int    `json:"status_code"`
	Error      string `json:"error"`
}

type assetReport struct {
	URL        string `json:"url"`
	Type       string `json:"type"`
	StatusCode int    `json:"status_code"`
	SizeBytes  int64  `json:"size_bytes"`
	Error      string `json:"error,omitempty"`
}

// Report describes the full crawler JSON report.
type Report = report

// PageReport describes one crawled page in the JSON report.
type PageReport = pageReport

// SEOReport describes extracted SEO metadata for a page.
type SEOReport = seoReport

// BrokenLink describes an unavailable link found on a page.
type BrokenLink = brokenLink

// AssetReport describes a static asset found on a page.
type AssetReport = assetReport

type assetReference struct {
	URL  string
	Type string
}

type fetchResult struct {
	StatusCode       int
	Body             []byte
	HasContentLength bool
	ContentLength    int64
}

type crawlItem struct {
	URL   string
	Depth int
}

type requestLimiter struct {
	interval      time.Duration
	mu            sync.Mutex
	nextRequestAt time.Time
}

// Analyze crawls a website and returns a JSON report.
func Analyze(ctx context.Context, opts Options) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	rootURL, err := normalizeRootURL(opts.URL)
	if err != nil {
		return nil, err
	}
	rootParsedURL, err := url.Parse(rootURL)
	if err != nil {
		return nil, err
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{}
	}

	maxDepth := opts.Depth
	if maxDepth < 1 {
		maxDepth = 1
	}

	pages := make([]pageReport, 0)
	queue := []crawlItem{{URL: rootURL, Depth: 0}}
	visitedPages := map[string]struct{}{rootURL: {}}
	assetCache := make(map[string]assetReport)
	limiter := newRequestLimiter(opts)
	now := nowFunc(opts)

	for len(queue) > 0 {
		if ctx.Err() != nil {
			break
		}

		item := queue[0]
		queue = queue[1:]

		page, crawlableLinks := analyzePage(ctx, limiter, client, item, rootParsedURL.Host, assetCache, opts, now)
		pages = append(pages, page)

		if ctx.Err() != nil {
			break
		}

		nextDepth := item.Depth + 1
		if nextDepth >= maxDepth {
			continue
		}

		for _, linkURL := range crawlableLinks {
			if _, seen := visitedPages[linkURL]; seen {
				continue
			}

			visitedPages[linkURL] = struct{}{}
			queue = append(queue, crawlItem{
				URL:   linkURL,
				Depth: nextDepth,
			})
		}
	}

	result := report{
		RootURL:     rootURL,
		Depth:       opts.Depth,
		GeneratedAt: formatTime(now()),
		Pages:       pages,
	}

	if opts.IndentJSON {
		return json.MarshalIndent(result, "", "  ")
	}

	return json.Marshal(result)
}

func analyzePage(
	ctx context.Context,
	limiter *requestLimiter,
	client *http.Client,
	item crawlItem,
	rootHost string,
	assetCache map[string]assetReport,
	opts Options,
	now func() time.Time,
) (pageReport, []string) {
	page := pageReport{
		URL:          item.URL,
		Depth:        item.Depth,
		DiscoveredAt: formatTime(now()),
	}
	crawlableLinks := make([]string, 0)

	fetchedPage, requestErr := fetchWithRetries(ctx, limiter, client, http.MethodGet, item.URL, opts)
	page.HTTPStatus = fetchedPage.StatusCode
	page.Status = statusFromHTTPStatus(fetchedPage.StatusCode)
	if requestErr != nil {
		page.Status = statusError
		page.Error = requestErr.Error()
	} else if page.Status == statusError {
		page.Error = errorFromStatus(fetchedPage.StatusCode)
	}

	if page.Status == statusOK {
		page.BrokenLinks = make([]brokenLink, 0)
		page.Assets = make([]assetReport, 0)

		root := parseHTML(fetchedPage.Body)
		if root != nil {
			page.SEO = extractSEO(root)
			page.Assets = collectAssets(ctx, limiter, client, item.URL, root, assetCache, opts)
			page.BrokenLinks, crawlableLinks = collectLinks(ctx, limiter, client, item.URL, root, rootHost, opts)
		}
	}

	return page, crawlableLinks
}

func normalizeRootURL(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", errors.New("url is required")
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("parse url: %w", err)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return "", errors.New("url must use http or https scheme")
	}
	if parsedURL.Host == "" {
		return "", errors.New("url must include host")
	}

	parsedURL.Fragment = ""

	return canonicalHTTPURLString(parsedURL), nil
}

func fetchWithRetries(
	ctx context.Context,
	limiter *requestLimiter,
	client *http.Client,
	method string,
	pageURL string,
	opts Options,
) (fetchResult, error) {
	attempts := opts.Retries + 1
	if attempts < 1 {
		attempts = 1
	}

	var lastResult fetchResult
	var lastErr error

	for attempt := 0; attempt < attempts; attempt++ {
		result, err := fetch(ctx, limiter, client, method, pageURL, opts)
		lastResult = result
		lastErr = err

		if err == nil && !shouldRetryHTTPStatus(result.StatusCode) {
			return result, nil
		}

		if ctx.Err() != nil {
			if err != nil {
				return lastResult, err
			}

			return lastResult, ctx.Err()
		}

		if err == nil {
			lastErr = fmt.Errorf("server returned %d %s", result.StatusCode, http.StatusText(result.StatusCode))
		}

		if attempt < attempts-1 {
			if waitErr := waitBeforeRetry(ctx); waitErr != nil {
				return lastResult, waitErr
			}
		}
	}

	return lastResult, lastErr
}

func fetch(
	ctx context.Context,
	limiter *requestLimiter,
	client *http.Client,
	method string,
	pageURL string,
	opts Options,
) (fetchResult, error) {
	if limiter != nil {
		if err := limiter.wait(ctx); err != nil {
			return fetchResult{}, err
		}
	}

	requestCtx := ctx
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		requestCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	request, err := http.NewRequestWithContext(requestCtx, method, pageURL, nil)
	if err != nil {
		return fetchResult{}, fmt.Errorf("create request: %w", err)
	}
	if opts.UserAgent != "" {
		request.Header.Set("User-Agent", opts.UserAgent)
	}

	response, err := client.Do(request)
	if err != nil {
		return fetchResult{}, normalizeRequestError(err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return fetchResult{StatusCode: response.StatusCode}, err
	}

	hasContentLength, contentLength, err := responseContentLength(response)
	if err != nil {
		return fetchResult{
			StatusCode: response.StatusCode,
			Body:       body,
		}, err
	}

	return fetchResult{
		StatusCode:       response.StatusCode,
		Body:             body,
		HasContentLength: hasContentLength,
		ContentLength:    contentLength,
	}, nil
}

func responseContentLength(response *http.Response) (bool, int64, error) {
	rawContentLength := strings.TrimSpace(response.Header.Get("Content-Length"))
	if rawContentLength == "" {
		return false, 0, nil
	}

	contentLength, err := strconv.ParseInt(rawContentLength, 10, 64)
	if err != nil {
		return false, 0, fmt.Errorf("parse Content-Length: %w", err)
	}
	if contentLength < 0 {
		return false, 0, errors.New("Content-Length is negative")
	}

	return true, contentLength, nil
}

func normalizeRequestError(err error) error {
	if err == nil {
		return nil
	}

	return errors.New(strings.ReplaceAll(err.Error(), ": server misbehaving", ": no such host"))
}

func nowFunc(opts Options) func() time.Time {
	if opts.Now != nil {
		return opts.Now
	}

	return time.Now
}

func formatTime(current time.Time) string {
	return current.UTC().Format(time.RFC3339)
}

func collectLinks(
	ctx context.Context,
	limiter *requestLimiter,
	client *http.Client,
	pageURL string,
	root *nethtml.Node,
	rootHost string,
	opts Options,
) ([]brokenLink, []string) {
	links := extractHTTPLinks(pageURL, root)
	brokenLinks := make([]brokenLink, 0)
	crawlableLinks := make([]string, 0)
	currentPageURL := canonicalLinkIdentity(pageURL)
	checkedLinks := make(map[string]struct{})

	for _, linkURL := range links {
		if ctx.Err() != nil {
			break
		}
		linkIdentity := canonicalLinkIdentity(linkURL)
		if linkIdentity == currentPageURL {
			continue
		}
		if _, seen := checkedLinks[linkIdentity]; seen {
			continue
		}
		checkedLinks[linkIdentity] = struct{}{}

		result, err := fetchWithRetries(ctx, limiter, client, http.MethodHead, linkURL, opts)
		if err != nil {
			if ctx.Err() != nil {
				break
			}

			if result.StatusCode > 0 {
				brokenLinks = append(brokenLinks, brokenLink{
					URL:        linkURL,
					StatusCode: result.StatusCode,
					Error:      errorFromStatus(result.StatusCode),
				})
				continue
			}

			brokenLinks = append(brokenLinks, brokenLink{
				URL:   linkURL,
				Error: err.Error(),
			})
			continue
		}

		if result.StatusCode >= http.StatusBadRequest {
			brokenLinks = append(brokenLinks, brokenLink{
				URL:        linkURL,
				StatusCode: result.StatusCode,
				Error:      errorFromStatus(result.StatusCode),
			})
			continue
		}

		if isInternalURL(linkURL, rootHost) {
			crawlableLinks = append(crawlableLinks, linkURL)
		}
	}

	sort.Strings(crawlableLinks)

	return brokenLinks, crawlableLinks
}

func collectAssets(
	ctx context.Context,
	limiter *requestLimiter,
	client *http.Client,
	pageURL string,
	root *nethtml.Node,
	assetCache map[string]assetReport,
	opts Options,
) []assetReport {
	assetReferences := extractAssets(pageURL, root)
	sortAssetReferences(assetReferences)
	assets := make([]assetReport, 0, len(assetReferences))

	for _, reference := range assetReferences {
		if ctx.Err() != nil {
			break
		}

		cachedAsset, ok := assetCache[reference.URL]
		if ok {
			assets = append(assets, cachedAsset)
			continue
		}

		asset := fetchAsset(ctx, limiter, client, reference, opts)
		assetCache[reference.URL] = asset
		assets = append(assets, asset)
	}

	return assets
}

func fetchAsset(
	ctx context.Context,
	limiter *requestLimiter,
	client *http.Client,
	reference assetReference,
	opts Options,
) assetReport {
	asset := assetReport{
		URL:  reference.URL,
		Type: reference.Type,
	}

	result, err := fetchWithRetries(ctx, limiter, client, http.MethodHead, reference.URL, opts)
	if err == nil && result.StatusCode < http.StatusBadRequest && !result.HasContentLength {
		result, err = fetchWithRetries(ctx, limiter, client, http.MethodGet, reference.URL, opts)
	}
	asset.StatusCode = result.StatusCode
	asset.SizeBytes = assetSize(result)
	if err != nil {
		asset.Error = err.Error()
		return asset
	}

	if result.StatusCode >= http.StatusBadRequest {
		asset.Error = errorFromStatus(result.StatusCode)
	}

	return asset
}

func assetSize(result fetchResult) int64 {
	if result.HasContentLength {
		return result.ContentLength
	}

	return int64(len(result.Body))
}

func isInternalURL(rawURL string, rootHost string) bool {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return false
	}

	return strings.EqualFold(parsedURL.Host, rootHost)
}

func newRequestLimiter(opts Options) *requestLimiter {
	interval := opts.Delay
	if opts.RPS > 0 {
		interval = time.Second / time.Duration(opts.RPS)
		if interval <= 0 {
			interval = time.Nanosecond
		}
	}
	if interval <= 0 {
		return nil
	}

	return &requestLimiter{interval: interval}
}

func (limiter *requestLimiter) wait(ctx context.Context) error {
	limiter.mu.Lock()

	now := time.Now()
	waitUntil := now
	if limiter.nextRequestAt.IsZero() || !limiter.nextRequestAt.After(now) {
		limiter.nextRequestAt = now.Add(limiter.interval)
	} else {
		waitUntil = limiter.nextRequestAt
		limiter.nextRequestAt = limiter.nextRequestAt.Add(limiter.interval)
	}

	limiter.mu.Unlock()

	waitFor := time.Until(waitUntil)
	if waitFor <= 0 {
		return nil
	}

	timer := time.NewTimer(waitFor)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func waitBeforeRetry(ctx context.Context) error {
	timer := time.NewTimer(defaultRetryDelay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func parseHTML(body []byte) *nethtml.Node {
	root, err := nethtml.Parse(bytes.NewReader(body))
	if err != nil {
		return nil
	}

	return root
}

func extractSEO(root *nethtml.Node) seoReport {
	var result seoReport
	var walk func(*nethtml.Node)
	walk = func(node *nethtml.Node) {
		if node.Type == nethtml.ElementNode {
			switch {
			case node.Data == "title" && !result.HasTitle:
				result.HasTitle = true
				result.Title = cleanText(textContent(node))
			case node.Data == "meta" && !result.HasDescription && isMetaDescription(node):
				result.HasDescription = true
				result.Description = cleanText(attributeValue(node, "content"))
			case node.Data == "h1":
				result.HasH1 = true
			}
		}

		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}

	walk(root)

	return result
}

func textContent(node *nethtml.Node) string {
	var builder strings.Builder
	var walk func(*nethtml.Node)
	walk = func(current *nethtml.Node) {
		if current.Type == nethtml.TextNode {
			builder.WriteString(current.Data)
			builder.WriteByte(' ')
		}

		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}

	walk(node)

	return builder.String()
}

func isMetaDescription(node *nethtml.Node) bool {
	return strings.EqualFold(attributeValue(node, "name"), "description")
}

func attributeValue(node *nethtml.Node, key string) string {
	for _, attr := range node.Attr {
		if strings.EqualFold(attr.Key, key) {
			return attr.Val
		}
	}

	return ""
}

func cleanText(text string) string {
	return strings.Join(strings.Fields(stdhtml.UnescapeString(text)), " ")
}

func extractAssets(pageURL string, root *nethtml.Node) []assetReference {
	baseURL, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}

	assets := make([]assetReference, 0)
	seenAssets := make(map[string]struct{})
	var walk func(*nethtml.Node)
	walk = func(node *nethtml.Node) {
		if node.Type == nethtml.ElementNode {
			if reference, ok := assetFromNode(baseURL, node); ok {
				if _, seen := seenAssets[reference.URL]; !seen {
					seenAssets[reference.URL] = struct{}{}
					assets = append(assets, reference)
				}
			}
		}

		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}

	walk(root)

	return assets
}

func assetFromNode(baseURL *url.URL, node *nethtml.Node) (assetReference, bool) {
	switch node.Data {
	case "img":
		return assetReferenceFromAttribute(baseURL, node, "src", "image")
	case "script":
		return assetReferenceFromAttribute(baseURL, node, "src", "script")
	case "link":
		if !isStylesheetLink(node) {
			return assetReference{}, false
		}

		return assetReferenceFromAttribute(baseURL, node, "href", "style")
	default:
		return assetReference{}, false
	}
}

func assetReferenceFromAttribute(
	baseURL *url.URL,
	node *nethtml.Node,
	attributeName string,
	assetType string,
) (assetReference, bool) {
	rawAssetURL := attributeValue(node, attributeName)
	assetURL, ok := absoluteHTTPURL(baseURL, rawAssetURL)
	if !ok {
		return assetReference{}, false
	}

	return assetReference{
		URL:  assetURL,
		Type: assetType,
	}, true
}

func isStylesheetLink(node *nethtml.Node) bool {
	rel := attributeValue(node, "rel")
	for _, token := range strings.Fields(rel) {
		if strings.EqualFold(token, "stylesheet") {
			return true
		}
	}

	return false
}

func extractHTTPLinks(pageURL string, root *nethtml.Node) []string {
	baseURL, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}

	links := make([]string, 0)
	seenLinks := make(map[string]struct{})
	var walk func(*nethtml.Node)
	walk = func(node *nethtml.Node) {
		if node.Type == nethtml.ElementNode && node.Data == "a" {
			if linkURL, ok := linkFromNode(baseURL, node); ok {
				if _, seen := seenLinks[linkURL]; !seen {
					seenLinks[linkURL] = struct{}{}
					links = append(links, linkURL)
				}
			}
		}

		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}

	walk(root)

	return links
}

func linkFromNode(baseURL *url.URL, node *nethtml.Node) (string, bool) {
	for _, attr := range node.Attr {
		if attr.Key != "href" {
			continue
		}

		return absoluteHTTPURL(baseURL, attr.Val)
	}

	return "", false
}

func absoluteHTTPURL(baseURL *url.URL, rawURL string) (string, bool) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || strings.HasPrefix(rawURL, "#") {
		return "", false
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	if parsedURL.Scheme == "" && looksLikeInvalidScheme(rawURL) {
		return "", false
	}

	absoluteURL := baseURL.ResolveReference(parsedURL)
	if absoluteURL.Scheme != "http" && absoluteURL.Scheme != "https" {
		return "", false
	}
	if absoluteURL.Host == "" {
		return "", false
	}

	return canonicalHTTPURLString(absoluteURL), true
}

func canonicalPageURL(rawURL string) string {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	return canonicalHTTPURLString(parsedURL)
}

func canonicalLinkIdentity(rawURL string) string {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	canonicalURL := *parsedURL
	canonicalURL.Scheme = strings.ToLower(canonicalURL.Scheme)
	canonicalURL.Host = canonicalHost(&canonicalURL)
	canonicalURL.Path = canonicalIdentityPath(canonicalURL.Path)
	canonicalURL.RawPath = ""
	canonicalURL.Fragment = ""
	if canonicalURL.Path == "/" && canonicalURL.RawQuery == "" {
		canonicalURL.Path = ""
	}

	return canonicalURL.String()
}

func canonicalHTTPURLString(parsedURL *url.URL) string {
	canonicalURL := *parsedURL
	canonicalURL.Scheme = strings.ToLower(canonicalURL.Scheme)
	canonicalURL.Host = canonicalHost(&canonicalURL)
	canonicalURL.Path = canonicalPath(canonicalURL.Path)
	canonicalURL.RawPath = ""
	canonicalURL.Fragment = ""
	if canonicalURL.Path == "/" && canonicalURL.RawQuery == "" {
		canonicalURL.Path = ""
		canonicalURL.RawPath = ""
	}

	return canonicalURL.String()
}

func canonicalPath(rawPath string) string {
	if rawPath == "" {
		return ""
	}

	cleanPath := path.Clean(rawPath)
	if cleanPath == "." {
		return ""
	}
	if strings.HasSuffix(rawPath, "/") && cleanPath != "/" {
		cleanPath += "/"
	}

	return cleanPath
}

func canonicalIdentityPath(rawPath string) string {
	cleanPath := canonicalPath(rawPath)
	lowerPath := strings.ToLower(cleanPath)
	for _, indexName := range []string{"/index.html", "/index.htm"} {
		if !strings.HasSuffix(lowerPath, indexName) {
			continue
		}

		parentPath := path.Dir(cleanPath)
		if parentPath == "/" || parentPath == "." {
			return "/"
		}

		return parentPath + "/"
	}

	return cleanPath
}

func canonicalHost(parsedURL *url.URL) string {
	host := strings.ToLower(parsedURL.Hostname())
	if host == "" {
		return ""
	}

	port := parsedURL.Port()
	if port == "" || isDefaultPort(parsedURL.Scheme, port) {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}

		return host
	}

	return net.JoinHostPort(host, port)
}

func isDefaultPort(scheme string, port string) bool {
	return (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
}

func looksLikeInvalidScheme(rawURL string) bool {
	colonIndex := strings.IndexByte(rawURL, ':')
	if colonIndex < 0 {
		return false
	}
	if colonIndex == 0 {
		return true
	}

	return !strings.ContainsAny(rawURL[:colonIndex], "/?#")
}

func sortAssetReferences(references []assetReference) {
	sort.SliceStable(references, func(leftIndex int, rightIndex int) bool {
		left := references[leftIndex]
		right := references[rightIndex]
		leftPriority := assetTypePriority(left.Type)
		rightPriority := assetTypePriority(right.Type)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}

		return left.URL < right.URL
	})
}

func assetTypePriority(assetType string) int {
	switch assetType {
	case "image":
		return 0
	case "script":
		return 1
	case "style":
		return 2
	default:
		return 3
	}
}

func statusFromHTTPStatus(statusCode int) string {
	if statusCode >= http.StatusOK && statusCode < http.StatusBadRequest {
		return statusOK
	}

	return statusError
}

func shouldRetryHTTPStatus(statusCode int) bool {
	return statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError
}

func errorFromStatus(statusCode int) string {
	if statusCode == 0 {
		return "request failed"
	}

	if statusText := http.StatusText(statusCode); statusText != "" {
		return statusText
	}

	return fmt.Sprintf("unexpected HTTP status %d", statusCode)
}
