package crawler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"

	"code/internal/fetcher"
	"code/internal/parser"
	nethtml "golang.org/x/net/html"
)

type crawlItem struct {
	URL   string
	Depth int
}

type pageAnalysis struct {
	Page           pageReport
	CrawlableLinks []string
	Done           bool
}

type indexedCrawlItem struct {
	Index int
	Item  crawlItem
}

type indexedPageAnalysis struct {
	Index    int
	Analysis pageAnalysis
}

type crawlerState struct {
	rootHost    string
	httpFetcher fetcher.Fetcher
	assetCache  *cachedResult[assetReport]
	linkCache   *cachedResult[linkCheckResult]
	now         func() time.Time
}

type linkCheckResult struct {
	Broken     bool
	StatusCode int
	Error      string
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

	workerCount := opts.Concurrency
	if workerCount < 1 {
		workerCount = 4
	}

	now := nowFunc(opts)
	var limiter fetcher.Limiter
	if requestLimiter := newRequestLimiter(opts); requestLimiter != nil {
		limiter = requestLimiter
	}
	state := crawlerState{
		rootHost: rootParsedURL.Host,
		httpFetcher: fetcher.Fetcher{
			Client:  client,
			Limiter: limiter,
			Options: fetcher.Options{
				Retries:   opts.Retries,
				Timeout:   opts.Timeout,
				UserAgent: opts.UserAgent,
			},
		},
		assetCache: newCachedResult[assetReport](),
		linkCache:  newCachedResult[linkCheckResult](),
		now:        now,
	}

	pages := make([]pageReport, 0)
	currentLevel := []crawlItem{{URL: rootURL, Depth: 0}}
	visitedPages := map[string]struct{}{
		canonicalLinkIdentity(rootURL): {},
	}

	for len(currentLevel) > 0 {
		if ctx.Err() != nil {
			break
		}

		analyses := analyzeLevel(ctx, &state, currentLevel, workerCount)
		for _, analysis := range analyses {
			if analysis.Done {
				pages = append(pages, analysis.Page)
			}
		}

		if ctx.Err() != nil {
			break
		}

		nextLevel := make([]crawlItem, 0)
		for _, analysis := range analyses {
			if !analysis.Done {
				continue
			}

			nextDepth := analysis.Page.Depth + 1
			if nextDepth >= maxDepth {
				continue
			}

			for _, linkURL := range analysis.CrawlableLinks {
				linkIdentity := canonicalLinkIdentity(linkURL)
				if _, seen := visitedPages[linkIdentity]; seen {
					continue
				}

				visitedPages[linkIdentity] = struct{}{}
				nextLevel = append(nextLevel, crawlItem{
					URL:   linkURL,
					Depth: nextDepth,
				})
			}
		}

		currentLevel = nextLevel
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

func analyzeLevel(
	ctx context.Context,
	state *crawlerState,
	items []crawlItem,
	workerCount int,
) []pageAnalysis {
	if workerCount > len(items) {
		workerCount = len(items)
	}
	if workerCount < 1 {
		workerCount = 1
	}

	jobs := make(chan indexedCrawlItem, len(items))
	results := make(chan indexedPageAnalysis, len(items))

	var wg sync.WaitGroup
	for workerIndex := 0; workerIndex < workerCount; workerIndex++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}

				page, crawlableLinks := analyzePage(ctx, state, job.Item)
				results <- indexedPageAnalysis{
					Index: job.Index,
					Analysis: pageAnalysis{
						Page:           page,
						CrawlableLinks: crawlableLinks,
						Done:           true,
					},
				}
			}
		}()
	}

	for index, item := range items {
		if ctx.Err() != nil {
			break
		}

		jobs <- indexedCrawlItem{
			Index: index,
			Item:  item,
		}
	}
	close(jobs)

	wg.Wait()
	close(results)

	analyses := make([]pageAnalysis, len(items))
	for result := range results {
		analyses[result.Index] = result.Analysis
	}

	return analyses
}

func analyzePage(
	ctx context.Context,
	state *crawlerState,
	item crawlItem,
) (pageReport, []string) {
	page := pageReport{
		URL:          item.URL,
		Depth:        item.Depth,
		DiscoveredAt: formatTime(state.now()),
	}
	crawlableLinks := make([]string, 0)

	fetchedPage, requestErr := state.httpFetcher.Fetch(ctx, http.MethodGet, item.URL)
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

		root := parser.Parse(fetchedPage.Body)
		if root != nil {
			page.SEO = seoFromParser(parser.ExtractSEO(root))
			page.Assets = collectAssets(ctx, state, item.URL, root)
			page.BrokenLinks, crawlableLinks = collectLinks(ctx, state, item.URL, root)
		}
	}

	return page, crawlableLinks
}

func collectLinks(
	ctx context.Context,
	state *crawlerState,
	pageURL string,
	root *nethtml.Node,
) ([]brokenLink, []string) {
	links := parser.ExtractHTTPLinks(pageURL, root)
	brokenLinks := make([]brokenLink, 0)
	crawlableLinks := make([]string, 0)
	currentPageURL := canonicalLinkIdentity(pageURL)
	reportedLinks := make(map[string]struct{})

	for _, linkURL := range links {
		if ctx.Err() != nil {
			break
		}
		linkIdentity := canonicalLinkIdentity(linkURL)
		if linkIdentity == currentPageURL {
			continue
		}
		if _, seen := reportedLinks[linkIdentity]; seen {
			continue
		}
		reportedLinks[linkIdentity] = struct{}{}

		checkResult, ok := state.linkCache.Get(ctx, linkIdentity, func() linkCheckResult {
			return checkLink(ctx, state, linkURL)
		})
		if !ok || ctx.Err() != nil {
			break
		}

		if checkResult.Broken {
			brokenLinks = append(brokenLinks, brokenLink{
				URL:        linkURL,
				StatusCode: checkResult.StatusCode,
				Error:      checkResult.Error,
			})
			continue
		}

		if isInternalURL(linkURL, state.rootHost) {
			crawlableLinks = append(crawlableLinks, linkURL)
		}
	}

	sort.Strings(crawlableLinks)

	return brokenLinks, crawlableLinks
}

func checkLink(ctx context.Context, state *crawlerState, linkURL string) linkCheckResult {
	result, err := state.httpFetcher.Fetch(ctx, http.MethodHead, linkURL)
	if err != nil {
		if result.StatusCode > 0 {
			return linkCheckResult{
				Broken:     true,
				StatusCode: result.StatusCode,
				Error:      errorFromStatus(result.StatusCode),
			}
		}

		return linkCheckResult{
			Broken: true,
			Error:  err.Error(),
		}
	}

	if result.StatusCode >= http.StatusBadRequest {
		return linkCheckResult{
			Broken:     true,
			StatusCode: result.StatusCode,
			Error:      errorFromStatus(result.StatusCode),
		}
	}

	return linkCheckResult{}
}

func collectAssets(
	ctx context.Context,
	state *crawlerState,
	pageURL string,
	root *nethtml.Node,
) []assetReport {
	assetReferences := parser.ExtractAssets(pageURL, root)
	assets := make([]assetReport, 0, len(assetReferences))

	for _, reference := range assetReferences {
		if ctx.Err() != nil {
			break
		}

		asset, ok := state.assetCache.Get(ctx, reference.URL, func() assetReport {
			return fetchAsset(ctx, state, reference)
		})
		if !ok {
			break
		}

		assets = append(assets, asset)
	}

	return assets
}

func fetchAsset(
	ctx context.Context,
	state *crawlerState,
	reference parser.AssetReference,
) assetReport {
	asset := assetReport{
		URL:  reference.URL,
		Type: reference.Type,
	}

	result, err := state.httpFetcher.Fetch(ctx, http.MethodHead, reference.URL)
	if err == nil && result.StatusCode < http.StatusBadRequest && !result.HasContentLength {
		result, err = state.httpFetcher.Fetch(ctx, http.MethodGet, reference.URL)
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

func assetSize(result fetcher.Result) int64 {
	if result.HasContentLength {
		return result.ContentLength
	}

	return int64(len(result.Body))
}

func seoFromParser(parsedSEO parser.SEO) seoReport {
	return seoReport{
		HasTitle:       parsedSEO.HasTitle,
		Title:          parsedSEO.Title,
		HasDescription: parsedSEO.HasDescription,
		Description:    parsedSEO.Description,
		HasH1:          parsedSEO.HasH1,
	}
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
