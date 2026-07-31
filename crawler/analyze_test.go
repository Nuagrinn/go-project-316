package crawler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"code/crawler"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

type analyzeReport struct {
	RootURL     string              `json:"root_url"`
	Depth       int                 `json:"depth"`
	GeneratedAt string              `json:"generated_at"`
	Pages       []analyzePageReport `json:"pages"`
}

type analyzePageReport struct {
	URL          string               `json:"url"`
	Depth        int                  `json:"depth"`
	HTTPStatus   int                  `json:"http_status"`
	Status       string               `json:"status"`
	Error        string               `json:"error"`
	SEO          analyzeSEOReport     `json:"seo"`
	BrokenLinks  []analyzeBrokenLink  `json:"broken_links"`
	Assets       []analyzeAssetReport `json:"assets"`
	DiscoveredAt string               `json:"discovered_at"`
}

type analyzeSEOReport struct {
	HasTitle       bool   `json:"has_title"`
	Title          string `json:"title"`
	HasDescription bool   `json:"has_description"`
	Description    string `json:"description"`
	HasH1          bool   `json:"has_h1"`
}

type analyzeBrokenLink struct {
	URL        string `json:"url"`
	StatusCode int    `json:"status_code"`
	Error      string `json:"error"`
}

type analyzeAssetReport struct {
	URL        string `json:"url"`
	Type       string `json:"type"`
	StatusCode int    `json:"status_code"`
	SizeBytes  int64  `json:"size_bytes"`
	Error      string `json:"error"`
}

func TestAnalyzeReturnsCanonicalJSONReport(t *testing.T) {
	t.Parallel()

	const pageURL = "https://example.com"
	const missingURL = "https://example.com/missing"
	const logoURL = "https://example.com/static/logo.png"
	const pageHTML = `
		<html>
			<head>
				<title>Example title</title>
				<meta name="description" content="Example description">
			</head>
			<body>
				<h1>Hello</h1>
				<a href="/missing">missing</a>
				<img src="/static/logo.png">
			</body>
		</html>`

	fixedTime := time.Date(2024, 6, 1, 12, 34, 56, 0, time.UTC)
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.String() {
			case pageURL:
				return responseWithBody(http.StatusOK, pageHTML), nil
			case missingURL:
				return responseWithStatus(http.StatusNotFound), nil
			case logoURL:
				return responseWithContentLength(http.StatusOK, "logo-body", "12345"), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		HTTPClient: client,
		Now: func() time.Time {
			return fixedTime
		},
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	expected := `{"root_url":"https://example.com","depth":1,"generated_at":"2024-06-01T12:34:56Z","pages":[{"url":"https://example.com","depth":0,"http_status":200,"status":"ok","seo":{"has_title":true,"title":"Example title","has_description":true,"description":"Example description","has_h1":true},"broken_links":[{"url":"https://example.com/missing","status_code":404,"error":"Not Found"}],"assets":[{"url":"https://example.com/static/logo.png","type":"image","status_code":200,"size_bytes":12345}],"discovered_at":"2024-06-01T12:34:56Z"}]}`
	if string(data) != expected {
		t.Fatalf("Analyze() JSON mismatch\nactual:   %s\nexpected: %s", data, expected)
	}
}

func TestAnalyzeIndentJSONOnlyChangesFormatting(t *testing.T) {
	t.Parallel()

	const pageURL = "https://example.com"
	const pageHTML = `<html><head><title>Example title</title></head><body><h1>Hello</h1></body></html>`

	fixedTime := time.Date(2024, 6, 1, 12, 34, 56, 0, time.UTC)
	newClient := func() *http.Client {
		return &http.Client{
			Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.URL.String() != pageURL {
					t.Fatalf("unexpected request to %q", request.URL.String())
				}

				return responseWithBody(http.StatusOK, pageHTML), nil
			}),
		}
	}
	options := crawler.Options{
		URL:   pageURL,
		Depth: 1,
		Now: func() time.Time {
			return fixedTime
		},
	}

	compactData, err := crawler.Analyze(context.Background(), withHTTPClient(options, newClient()))
	if err != nil {
		t.Fatalf("Analyze() compact error = %v", err)
	}

	indentedOptions := withHTTPClient(options, newClient())
	indentedOptions.IndentJSON = true
	indentedData, err := crawler.Analyze(context.Background(), indentedOptions)
	if err != nil {
		t.Fatalf("Analyze() indented error = %v", err)
	}

	if string(indentedData) == string(compactData) {
		t.Fatal("IndentJSON=true did not change formatting")
	}
	if !strings.Contains(string(indentedData), "\n") {
		t.Fatal("indented JSON has no line breaks")
	}
	if compactJSON(t, indentedData) != string(compactData) {
		t.Fatalf("IndentJSON changed JSON content\nindented: %s\ncompact:  %s", indentedData, compactData)
	}
}

func TestAnalyzeSuccessfulRequest(t *testing.T) {
	t.Parallel()

	userAgentCh := make(chan string, 1)
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			userAgentCh <- request.Header.Get("User-Agent")

			return responseWithStatus(http.StatusOK), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        "https://example.com",
		Depth:      1,
		Timeout:    time.Second,
		UserAgent:  "hexlet-go-crawler-test",
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        "https://example.com",
		Depth:      0,
		HTTPStatus: http.StatusOK,
		Status:     "ok",
		Error:      "",
	})

	if result.RootURL != "https://example.com" {
		t.Fatalf("RootURL = %q, want %q", result.RootURL, "https://example.com")
	}
	if result.Depth != 1 {
		t.Fatalf("Depth = %d, want 1", result.Depth)
	}
	if _, err := time.Parse(time.RFC3339, result.GeneratedAt); err != nil {
		t.Fatalf("GeneratedAt is not RFC3339: %q", result.GeneratedAt)
	}

	select {
	case userAgent := <-userAgentCh:
		if userAgent != "hexlet-go-crawler-test" {
			t.Fatalf("User-Agent = %q, want %q", userAgent, "hexlet-go-crawler-test")
		}
	default:
		t.Fatal("HTTP client was not called")
	}
}

func TestAnalyzeHTTPErrorStatuses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
	}{
		{
			name:       "not found",
			statusCode: http.StatusNotFound,
		},
		{
			name:       "server error",
			statusCode: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			client := &http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return responseWithStatus(tt.statusCode), nil
				}),
			}

			data, err := crawler.Analyze(context.Background(), crawler.Options{
				URL:        "https://example.com",
				Depth:      1,
				HTTPClient: client,
			})
			if err != nil {
				t.Fatalf("Analyze() error = %v", err)
			}

			result := decodeReport(t, data)
			assertPage(t, result, analyzePageReport{
				URL:        "https://example.com",
				Depth:      0,
				HTTPStatus: tt.statusCode,
				Status:     "error",
			})

			if result.Pages[0].Error == "" {
				t.Fatal("Pages[0].Error is empty")
			}
		})
	}
}

func TestAnalyzeNetworkFailure(t *testing.T) {
	t.Parallel()

	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return nil, errors.New("network is unavailable")
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        "https://example.com",
		Depth:      1,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        "https://example.com",
		Depth:      0,
		HTTPStatus: 0,
		Status:     "error",
	})

	if !strings.Contains(result.Pages[0].Error, "network is unavailable") {
		t.Fatalf("Pages[0].Error = %q, want network error", result.Pages[0].Error)
	}
}

func TestAnalyzeRetriesTemporaryFailureUntilSuccess(t *testing.T) {
	const pageURL = "https://example.com"
	const pageHTML = `<html><body><h1>OK</h1></body></html>`

	requestTimes := make([]time.Time, 0)
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			requestTimes = append(requestTimes, time.Now())
			if len(requestTimes) == 1 {
				return nil, errors.New("temporary network failure")
			}

			return responseWithBody(http.StatusOK, pageHTML), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		Retries:    2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        pageURL,
		Depth:      0,
		HTTPStatus: http.StatusOK,
		Status:     "ok",
	})
	if len(requestTimes) != 2 {
		t.Fatalf("len(requestTimes) = %d, want 2", len(requestTimes))
	}
	assertRequestIntervals(t, requestTimes, 5*time.Millisecond)
}

func TestAnalyzeRetriesUseIncreasingBackoff(t *testing.T) {
	const pageURL = "https://example.com"
	const pageHTML = `<html><body><h1>OK</h1></body></html>`

	requestTimes := make([]time.Time, 0)
	statuses := []int{
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusOK,
	}
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			requestTimes = append(requestTimes, time.Now())
			status := statuses[len(requestTimes)-1]
			if status == http.StatusOK {
				return responseWithBody(status, pageHTML), nil
			}

			return responseWithStatus(status), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		Retries:    2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        pageURL,
		Depth:      0,
		HTTPStatus: http.StatusOK,
		Status:     "ok",
	})
	if len(requestTimes) != 3 {
		t.Fatalf("len(requestTimes) = %d, want 3", len(requestTimes))
	}

	secondInterval := requestTimes[2].Sub(requestTimes[1])
	if secondInterval < 15*time.Millisecond {
		t.Fatalf("second retry interval = %s, want increasing backoff", secondInterval)
	}
}

func TestAnalyzeRetriesTooManyRequestsUntilSuccess(t *testing.T) {
	t.Parallel()

	const pageURL = "https://example.com"
	const pageHTML = `<html><body><h1>OK</h1></body></html>`

	requestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			requestCount++
			if requestCount == 1 {
				return responseWithStatus(http.StatusTooManyRequests), nil
			}

			return responseWithBody(http.StatusOK, pageHTML), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		Retries:    2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        pageURL,
		Depth:      0,
		HTTPStatus: http.StatusOK,
		Status:     "ok",
	})
	if requestCount != 2 {
		t.Fatalf("requestCount = %d, want 2", requestCount)
	}
}

func TestAnalyzeStopsRetriesAfterLimitAndReportsLastAttempt(t *testing.T) {
	const pageURL = "https://example.com"
	statuses := []int{
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusOK,
	}

	requestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			status := statuses[requestCount]
			requestCount++

			return responseWithStatus(status), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		Retries:    2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        pageURL,
		Depth:      0,
		HTTPStatus: http.StatusServiceUnavailable,
		Status:     "error",
	})
	if requestCount != 3 {
		t.Fatalf("requestCount = %d, want 3", requestCount)
	}
	if requestCount > 2+1 {
		t.Fatalf("requestCount = %d, want not more than retries + 1", requestCount)
	}
	if !strings.Contains(result.Pages[0].Error, "503") {
		t.Fatalf("Pages[0].Error = %q, want final 503 error", result.Pages[0].Error)
	}
}

func TestAnalyzeStopsRetriesWhenContextIsCanceled(t *testing.T) {
	t.Parallel()

	const pageURL = "https://example.com"

	ctx, cancel := context.WithCancel(context.Background())
	requestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			requestCount++
			cancel()

			return nil, context.Canceled
		}),
	}

	data, err := crawler.Analyze(ctx, crawler.Options{
		URL:        pageURL,
		Depth:      1,
		Retries:    2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        pageURL,
		Depth:      0,
		HTTPStatus: 0,
		Status:     "error",
	})
	if requestCount != 1 {
		t.Fatalf("requestCount = %d, want 1", requestCount)
	}
}

func TestAnalyzeDoesNotRetryPermanentClientError(t *testing.T) {
	t.Parallel()

	const pageURL = "https://example.com"

	requestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			requestCount++
			if requestCount > 1 {
				t.Fatal("404 response should not be retried")
			}

			return responseWithStatus(http.StatusNotFound), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		Retries:    2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        pageURL,
		Depth:      0,
		HTTPStatus: http.StatusNotFound,
		Status:     "error",
	})
	if requestCount != 1 {
		t.Fatalf("requestCount = %d, want 1", requestCount)
	}
}

func TestAnalyzeTimeout(t *testing.T) {
	t.Parallel()

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			<-request.Context().Done()

			return nil, request.Context().Err()
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        "https://example.com",
		Depth:      1,
		Timeout:    10 * time.Millisecond,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        "https://example.com",
		Depth:      0,
		HTTPStatus: 0,
		Status:     "error",
	})

	if !strings.Contains(result.Pages[0].Error, "deadline exceeded") {
		t.Fatalf("Pages[0].Error = %q, want timeout error", result.Pages[0].Error)
	}
}

func TestAnalyzeReportsOnlyBrokenLinks(t *testing.T) {
	t.Parallel()

	const pageURL = "http://simple.test/blog/index.html"
	const pageHTML = `
		<html>
			<body>
				<a href="/about.html">working link</a>
				<a href="./">current directory index</a>
				<a href="../assets/ghost.css">broken link</a>
				<a href="HTTP://SIMPLE.TEST:80/assets/ghost.css#duplicate">same broken link</a>
				<a href="../blog/../assets/ghost.css">same broken link with dot segments</a>
				<a href="/api/search">server failure</a>
				<a href="https://cdn.simple.test/app.js">network failure</a>
				<a href="">empty link</a>
				<a href="#content">fragment link</a>
				<a href=":not-a-url">invalid link</a>
				<a href="mailto:team@simple.test">mail link</a>
				<a href="javascript:void(0)">script link</a>
			</body>
		</html>`

	seenRequests := make(map[string]int)
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			requestURL := request.URL.String()
			seenRequests[requestURL]++

			switch requestURL {
			case pageURL:
				return responseWithBody(http.StatusOK, pageHTML), nil
			case "http://simple.test/about.html":
				return responseWithStatus(http.StatusOK), nil
			case "http://simple.test/assets/ghost.css":
				return responseWithStatus(http.StatusNotFound), nil
			case "http://simple.test/api/search":
				return responseWithStatus(http.StatusInternalServerError), nil
			case "https://cdn.simple.test/app.js":
				return nil, errors.New("lookup cdn.simple.test: no such host")
			default:
				t.Fatalf("unexpected request to %q", requestURL)

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertPage(t, result, analyzePageReport{
		URL:        pageURL,
		Depth:      0,
		HTTPStatus: http.StatusOK,
		Status:     "ok",
	})

	actualBrokenLinks := result.Pages[0].BrokenLinks
	expectedBrokenLinks := []analyzeBrokenLink{
		{
			URL:        "http://simple.test/assets/ghost.css",
			StatusCode: http.StatusNotFound,
		},
		{
			URL:        "http://simple.test/api/search",
			StatusCode: http.StatusInternalServerError,
		},
		{
			URL:   "https://cdn.simple.test/app.js",
			Error: "lookup cdn.simple.test: no such host",
		},
	}
	if len(actualBrokenLinks) != len(expectedBrokenLinks) {
		t.Fatalf("len(BrokenLinks) = %d, want %d: %#v", len(actualBrokenLinks), len(expectedBrokenLinks), actualBrokenLinks)
	}
	for index, expected := range expectedBrokenLinks {
		actual := actualBrokenLinks[index]
		if actual.URL != expected.URL {
			t.Fatalf("BrokenLinks[%d].URL = %q, want %q", index, actual.URL, expected.URL)
		}
		if actual.StatusCode != expected.StatusCode {
			t.Fatalf("BrokenLinks[%d].StatusCode = %d, want %d", index, actual.StatusCode, expected.StatusCode)
		}
		if expected.Error != "" && !strings.Contains(actual.Error, expected.Error) {
			t.Fatalf("BrokenLinks[%d].Error = %q, want to contain %q", index, actual.Error, expected.Error)
		}
	}

	ignoredURLs := []string{
		"http://simple.test/blog/index.html",
		"mailto:team@simple.test",
		"javascript:void(0)",
	}
	for _, ignoredURL := range ignoredURLs {
		if seenRequests[ignoredURL] > 1 {
			t.Fatalf("ignored URL %q was requested %d times", ignoredURL, seenRequests[ignoredURL])
		}
	}
}

func TestAnalyzeBrokenLinkReflectsLastRetryAttempt(t *testing.T) {
	const pageURL = "http://simple.test"
	const linkURL = "http://simple.test/unstable.css"
	const pageHTML = `<html><body><a href="/unstable.css">unstable</a></body></html>`

	linkRequestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.String() {
			case pageURL:
				return responseWithBody(http.StatusOK, pageHTML), nil
			case linkURL:
				linkRequestCount++
				if linkRequestCount == 1 {
					return responseWithStatus(http.StatusInternalServerError), nil
				}

				return responseWithStatus(http.StatusNotFound), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		Retries:    2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages[0].BrokenLinks) != 1 {
		t.Fatalf("len(BrokenLinks) = %d, want 1", len(result.Pages[0].BrokenLinks))
	}
	actual := result.Pages[0].BrokenLinks[0]
	if actual.URL != linkURL {
		t.Fatalf("BrokenLinks[0].URL = %q, want %q", actual.URL, linkURL)
	}
	if actual.StatusCode != http.StatusNotFound {
		t.Fatalf("BrokenLinks[0].StatusCode = %d, want %d", actual.StatusCode, http.StatusNotFound)
	}
	if linkRequestCount != 2 {
		t.Fatalf("linkRequestCount = %d, want 2", linkRequestCount)
	}
}

func TestAnalyzeReportsAssetsAndUsesCache(t *testing.T) {
	t.Parallel()

	const rootURL = "http://assets.test"
	const childURL = "http://assets.test/child.html"
	const imageURL = "http://assets.test/static/logo.png"
	const scriptURL = "http://assets.test/static/app.js"
	const styleURL = "http://assets.test/static/missing.css"

	rootHTML := `
		<html>
			<head>
				<link rel="stylesheet" href="/static/missing.css">
			</head>
			<body>
				<img src="/static/logo.png">
				<img src="/static/logo.png#duplicate">
				<script src="/static/app.js"></script>
				<a href="/child.html">child</a>
			</body>
		</html>`
	childHTML := `
		<html>
			<body>
				<img src="/static/logo.png">
			</body>
		</html>`

	requests := make(map[string]int)
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			requests[request.URL.String()]++
			requests[request.Method+" "+request.URL.String()]++

			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case childURL:
				return responseWithBody(http.StatusOK, childHTML), nil
			case imageURL:
				return responseWithContentLength(http.StatusOK, "image-body-is-longer-than-header", "12345"), nil
			case scriptURL:
				return responseWithBody(http.StatusOK, "let x=1;"), nil
			case styleURL:
				return responseWithBody(http.StatusNotFound, "missing css"), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        rootURL,
		Depth:      2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 2 {
		t.Fatalf("len(Pages) = %d, want 2", len(result.Pages))
	}

	pagesByURL := pagesByURL(result.Pages)
	rootPage := pagesByURL[rootURL]
	childPage := pagesByURL[childURL]

	expectedRootAssets := []analyzeAssetReport{
		{
			URL:        imageURL,
			Type:       "image",
			StatusCode: http.StatusOK,
			SizeBytes:  12345,
			Error:      "",
		},
		{
			URL:        scriptURL,
			Type:       "script",
			StatusCode: http.StatusOK,
			SizeBytes:  int64(len("let x=1;")),
			Error:      "",
		},
		{
			URL:        styleURL,
			Type:       "style",
			StatusCode: http.StatusNotFound,
			SizeBytes:  int64(len("missing css")),
			Error:      "Not Found",
		},
	}
	assertAssets(t, rootPage.Assets, expectedRootAssets)

	expectedChildAssets := []analyzeAssetReport{
		{
			URL:        imageURL,
			Type:       "image",
			StatusCode: http.StatusOK,
			SizeBytes:  12345,
			Error:      "",
		},
	}
	assertAssets(t, childPage.Assets, expectedChildAssets)

	if requests[http.MethodHead+" "+imageURL] != 1 {
		t.Fatalf("image asset HEAD requested %d times, want 1", requests[http.MethodHead+" "+imageURL])
	}
	if requests[http.MethodHead+" "+scriptURL] != 1 {
		t.Fatalf("script asset HEAD requested %d times, want 1", requests[http.MethodHead+" "+scriptURL])
	}
	if requests[http.MethodGet+" "+scriptURL] != 1 {
		t.Fatalf("script asset GET requested %d times, want 1", requests[http.MethodGet+" "+scriptURL])
	}
	if requests[http.MethodHead+" "+styleURL] != 1 {
		t.Fatalf("style asset HEAD requested %d times, want 1", requests[http.MethodHead+" "+styleURL])
	}
}

func TestAnalyzeRespectsDepthLimit(t *testing.T) {
	t.Parallel()

	const pageURL = "http://simple.test"
	const pageHTML = `
		<html>
			<body>
				<a href="/child.html">child</a>
				<a href="https://external.test/page.html">external</a>
			</body>
		</html>`

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.String() {
			case pageURL:
				return responseWithBody(http.StatusOK, pageHTML), nil
			case "http://simple.test/child.html", "https://external.test/page.html":
				return responseWithStatus(http.StatusOK), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 1 {
		t.Fatalf("len(Pages) = %d, want 1", len(result.Pages))
	}
	if result.Pages[0].URL != pageURL {
		t.Fatalf("Pages[0].URL = %q, want %q", result.Pages[0].URL, pageURL)
	}
	if result.Pages[0].Depth != 0 {
		t.Fatalf("Pages[0].Depth = %d, want 0", result.Pages[0].Depth)
	}
}

func TestAnalyzeCrawlsInternalPagesOnceAndSkipsExternalPages(t *testing.T) {
	t.Parallel()

	const rootURL = "http://simple.test"
	const firstURL = "http://simple.test/first.html"
	const secondURL = "http://simple.test/second.html"
	const externalURL = "https://external.test/page.html"

	pages := map[string]string{
		rootURL: `
			<html>
				<head>
					<title>Root &amp; Home</title>
					<meta name="description" content="Root &amp; description">
				</head>
				<body>
					<h1>Root</h1>
					<a href="/first.html">first</a>
					<a href="/second.html">second</a>
					<a href="/first.html#duplicate">first duplicate</a>
					<a href="https://external.test/page.html">external</a>
				</body>
			</html>`,
		firstURL: `
			<html>
				<head>
					<title>First &amp; Page</title>
					<meta name="description" content="First description">
				</head>
				<body>
					<h1>First</h1>
				</body>
			</html>`,
		secondURL: `
			<html>
				<head>
					<title>Second Page</title>
					<meta name="description" content="Second &amp; description">
				</head>
				<body>
					<h1>Second</h1>
				</body>
			</html>`,
		externalURL: `
			<html>
				<head><title>External Page</title></head>
				<body><h1>External</h1></body>
			</html>`,
	}

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			body, ok := pages[request.URL.String()]
			if !ok {
				t.Fatalf("unexpected request to %q", request.URL.String())
			}

			return responseWithBody(http.StatusOK, body), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        rootURL,
		Depth:      2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 3 {
		t.Fatalf("len(Pages) = %d, want 3", len(result.Pages))
	}

	expectedPages := map[string]struct {
		depth int
		seo   analyzeSEOReport
	}{
		rootURL: {
			depth: 0,
			seo: analyzeSEOReport{
				HasTitle:       true,
				Title:          "Root & Home",
				HasDescription: true,
				Description:    "Root & description",
				HasH1:          true,
			},
		},
		firstURL: {
			depth: 1,
			seo: analyzeSEOReport{
				HasTitle:       true,
				Title:          "First & Page",
				HasDescription: true,
				Description:    "First description",
				HasH1:          true,
			},
		},
		secondURL: {
			depth: 1,
			seo: analyzeSEOReport{
				HasTitle:       true,
				Title:          "Second Page",
				HasDescription: true,
				Description:    "Second & description",
				HasH1:          true,
			},
		},
	}

	seenPages := make(map[string]int)
	for _, page := range result.Pages {
		seenPages[page.URL]++
		expected, ok := expectedPages[page.URL]
		if !ok {
			t.Fatalf("unexpected page in report: %q", page.URL)
		}
		if page.Depth != expected.depth {
			t.Fatalf("page %q depth = %d, want %d", page.URL, page.Depth, expected.depth)
		}
		assertSEO(t, page.SEO, expected.seo)
	}

	for pageURL := range expectedPages {
		if seenPages[pageURL] != 1 {
			t.Fatalf("page %q appears %d times, want 1", pageURL, seenPages[pageURL])
		}
	}
	if seenPages[externalURL] != 0 {
		t.Fatalf("external page %q appears in pages", externalURL)
	}
}

func TestAnalyzeUsesWorkerPoolForPagesAtSameDepth(t *testing.T) {
	const rootURL = "http://workers.test"
	const firstURL = "http://workers.test/first.html"
	const secondURL = "http://workers.test/second.html"
	const rootHTML = `
		<html>
			<body>
				<a href="/first.html">first</a>
				<a href="/second.html">second</a>
			</body>
		</html>`

	bothStarted := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	inFlight := 0
	bothStartedClosed := false

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case firstURL, secondURL:
				if request.Method == http.MethodHead {
					return responseWithStatus(http.StatusOK), nil
				}

				mu.Lock()
				inFlight++
				if inFlight == 2 && !bothStartedClosed {
					close(bothStarted)
					bothStartedClosed = true
				}
				mu.Unlock()

				select {
				case <-release:
				case <-request.Context().Done():
					return nil, request.Context().Err()
				}

				return responseWithBody(http.StatusOK, `<html><body><h1>child</h1></body></html>`), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	done := make(chan error, 1)
	var data []byte
	go func() {
		var err error
		data, err = crawler.Analyze(context.Background(), crawler.Options{
			URL:         rootURL,
			Depth:       2,
			Concurrency: 2,
			HTTPClient:  client,
		})
		done <- err
	}()

	select {
	case <-bothStarted:
		close(release)
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("child pages were not requested concurrently")
	}

	if err := <-done; err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 3 {
		t.Fatalf("len(Pages) = %d, want 3", len(result.Pages))
	}
}

func TestAnalyzeCachesLinkChecksAcrossPages(t *testing.T) {
	const rootURL = "http://cache.test"
	const firstURL = "http://cache.test/first.html"
	const secondURL = "http://cache.test/second.html"
	const externalURL = "https://external.test/missing"
	const rootHTML = `
		<html>
			<body>
				<a href="/first.html">first</a>
				<a href="/second.html">second</a>
			</body>
		</html>`
	const childHTML = `<html><body><a href="https://external.test/missing">missing</a></body></html>`

	var mu sync.Mutex
	externalRequests := 0
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case firstURL, secondURL:
				if request.Method == http.MethodHead {
					return responseWithStatus(http.StatusOK), nil
				}

				return responseWithBody(http.StatusOK, childHTML), nil
			case externalURL:
				mu.Lock()
				externalRequests++
				mu.Unlock()

				time.Sleep(20 * time.Millisecond)

				return responseWithStatus(http.StatusNotFound), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:         rootURL,
		Depth:       2,
		Concurrency: 2,
		HTTPClient:  client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	pages := pagesByURL(result.Pages)
	for _, pageURL := range []string{firstURL, secondURL} {
		page := pages[pageURL]
		if len(page.BrokenLinks) != 1 {
			t.Fatalf("page %q broken links = %d, want 1", pageURL, len(page.BrokenLinks))
		}
		if page.BrokenLinks[0].URL != externalURL {
			t.Fatalf("page %q broken link = %q, want %q", pageURL, page.BrokenLinks[0].URL, externalURL)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if externalRequests != 1 {
		t.Fatalf("external link requested %d times, want 1", externalRequests)
	}
}

func TestAnalyzeReturnsPartialReportWhenContextIsCanceled(t *testing.T) {
	t.Parallel()

	const rootURL = "http://simple.test"
	const childURL = "http://simple.test/child.html"
	const rootHTML = `<html><body><a href="/child.html">child</a></body></html>`

	ctx, cancel := context.WithCancel(context.Background())
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case childURL:
				cancel()

				return nil, context.Canceled
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(ctx, crawler.Options{
		URL:        rootURL,
		Depth:      2,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 1 {
		t.Fatalf("len(Pages) = %d, want partial report with 1 page", len(result.Pages))
	}
	if result.Pages[0].URL != rootURL {
		t.Fatalf("Pages[0].URL = %q, want %q", result.Pages[0].URL, rootURL)
	}
}

func TestAnalyzeAppliesDelayBetweenRequests(t *testing.T) {
	const rootURL = "http://speed.test"
	const firstURL = "http://speed.test/first.html"
	const secondURL = "http://speed.test/second.html"
	const rootHTML = `
		<html>
			<body>
				<a href="/first.html">first</a>
				<a href="/second.html">second</a>
			</body>
		</html>`
	const delay = 30 * time.Millisecond

	requestTimes := make([]time.Time, 0)
	var mu sync.Mutex
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			mu.Lock()
			requestTimes = append(requestTimes, time.Now())
			mu.Unlock()

			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case firstURL, secondURL:
				return responseWithStatus(http.StatusOK), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        rootURL,
		Depth:      1,
		Delay:      delay,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 1 {
		t.Fatalf("len(Pages) = %d, want 1", len(result.Pages))
	}
	assertRequestIntervals(t, requestTimes, delay)
}

func TestAnalyzeUsesRPSWhenDelayIsAlsoSet(t *testing.T) {
	const rootURL = "http://speed.test"
	const childURL = "http://speed.test/child.html"
	const rootHTML = `<html><body><a href="/child.html">child</a></body></html>`
	const rpsInterval = 20 * time.Millisecond

	requestTimes := make([]time.Time, 0)
	var mu sync.Mutex
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			mu.Lock()
			requestTimes = append(requestTimes, time.Now())
			mu.Unlock()

			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case childURL:
				return responseWithStatus(http.StatusOK), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	start := time.Now()
	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        rootURL,
		Depth:      1,
		Delay:      time.Hour,
		RPS:        50,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Analyze() took %s, RPS should override one-hour delay", elapsed)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 1 {
		t.Fatalf("len(Pages) = %d, want 1", len(result.Pages))
	}
	assertRequestIntervals(t, requestTimes, rpsInterval)
}

func TestAnalyzeWithoutRateLimitDoesNotTimeout(t *testing.T) {
	t.Parallel()

	const rootURL = "http://speed.test"
	const childURL = "http://speed.test/child.html"
	const rootHTML = `<html><body><a href="/child.html">child</a></body></html>`

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case childURL:
				return responseWithStatus(http.StatusOK), nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	data, err := crawler.Analyze(ctx, crawler.Options{
		URL:        rootURL,
		Depth:      1,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 1 {
		t.Fatalf("len(Pages) = %d, want 1", len(result.Pages))
	}
}

func TestAnalyzeCancelsRateLimitWait(t *testing.T) {
	const rootURL = "http://speed.test"
	const childURL = "http://speed.test/child.html"
	const rootHTML = `<html><body><a href="/child.html">child</a></body></html>`

	requestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			requestCount++
			switch request.URL.String() {
			case rootURL:
				return responseWithBody(http.StatusOK, rootHTML), nil
			case childURL:
				t.Fatal("child request should not start after context cancellation")

				return nil, nil
			default:
				t.Fatalf("unexpected request to %q", request.URL.String())

				return nil, nil
			}
		}),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(20*time.Millisecond, cancel)
	defer timer.Stop()

	start := time.Now()
	data, err := crawler.Analyze(ctx, crawler.Options{
		URL:        rootURL,
		Depth:      1,
		Delay:      time.Hour,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Analyze() took %s, want cancellation to stop rate-limit wait quickly", elapsed)
	}
	if requestCount != 1 {
		t.Fatalf("requestCount = %d, want 1", requestCount)
	}

	result := decodeReport(t, data)
	if len(result.Pages) != 1 {
		t.Fatalf("len(Pages) = %d, want partial report with 1 page", len(result.Pages))
	}
}

func TestAnalyzeReportsSEOFields(t *testing.T) {
	t.Parallel()

	const pageURL = "http://example.test"
	const pageHTML = `
		<html>
			<head>
				<title>
					Example &amp; Test
				</title>
				<meta name="description" content="Fast &amp; clear crawler report">
			</head>
			<body>
				<h1>Welcome &amp; Start</h1>
			</body>
		</html>`

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != pageURL {
				t.Fatalf("unexpected request to %q", request.URL.String())
			}

			return responseWithBody(http.StatusOK, pageHTML), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertSEO(t, result.Pages[0].SEO, analyzeSEOReport{
		HasTitle:       true,
		Title:          "Example & Test",
		HasDescription: true,
		Description:    "Fast & clear crawler report",
		HasH1:          true,
	})
}

func TestAnalyzeReportsEmptySEOWhenElementsAreMissing(t *testing.T) {
	t.Parallel()

	const pageURL = "http://example.test"
	const pageHTML = `
		<html>
			<head></head>
			<body>
				<p>Plain page without SEO tags.</p>
			</body>
		</html>`

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != pageURL {
				t.Fatalf("unexpected request to %q", request.URL.String())
			}

			return responseWithBody(http.StatusOK, pageHTML), nil
		}),
	}

	data, err := crawler.Analyze(context.Background(), crawler.Options{
		URL:        pageURL,
		Depth:      1,
		HTTPClient: client,
	})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}

	result := decodeReport(t, data)
	assertSEO(t, result.Pages[0].SEO, analyzeSEOReport{})
}

func responseWithStatus(statusCode int) *http.Response {
	return responseWithBody(statusCode, http.StatusText(statusCode))
}

func responseWithBody(statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func responseWithContentLength(statusCode int, body string, contentLength string) *http.Response {
	response := responseWithBody(statusCode, body)
	response.Header.Set("Content-Length", contentLength)

	return response
}

func withHTTPClient(options crawler.Options, client *http.Client) crawler.Options {
	options.HTTPClient = client

	return options
}

func compactJSON(t *testing.T, data []byte) string {
	t.Helper()

	var buffer bytes.Buffer
	if err := json.Compact(&buffer, data); err != nil {
		t.Fatalf("json.Compact() error = %v", err)
	}

	return buffer.String()
}

func decodeReport(t *testing.T, data []byte) analyzeReport {
	t.Helper()

	var result analyzeReport
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}

	return result
}

func assertPage(t *testing.T, result analyzeReport, expected analyzePageReport) {
	t.Helper()

	if len(result.Pages) != 1 {
		t.Fatalf("len(Pages) = %d, want 1", len(result.Pages))
	}

	actual := result.Pages[0]
	if actual.URL != expected.URL {
		t.Fatalf("Pages[0].URL = %q, want %q", actual.URL, expected.URL)
	}
	if actual.Depth != expected.Depth {
		t.Fatalf("Pages[0].Depth = %d, want %d", actual.Depth, expected.Depth)
	}
	if actual.HTTPStatus != expected.HTTPStatus {
		t.Fatalf("Pages[0].HTTPStatus = %d, want %d", actual.HTTPStatus, expected.HTTPStatus)
	}
	if actual.Status != expected.Status {
		t.Fatalf("Pages[0].Status = %q, want %q", actual.Status, expected.Status)
	}
	if expected.Error != "" && actual.Error != expected.Error {
		t.Fatalf("Pages[0].Error = %q, want %q", actual.Error, expected.Error)
	}
	if actual.Status == "ok" {
		if actual.BrokenLinks == nil {
			t.Fatal("Pages[0].BrokenLinks is nil")
		}
		if actual.Assets == nil {
			t.Fatal("Pages[0].Assets is nil")
		}
	}
	if _, err := time.Parse(time.RFC3339, actual.DiscoveredAt); err != nil {
		t.Fatalf("Pages[0].DiscoveredAt is not RFC3339: %q", actual.DiscoveredAt)
	}
}

func pagesByURL(pages []analyzePageReport) map[string]analyzePageReport {
	result := make(map[string]analyzePageReport, len(pages))
	for _, page := range pages {
		result[page.URL] = page
	}

	return result
}

func assertAssets(t *testing.T, actual []analyzeAssetReport, expected []analyzeAssetReport) {
	t.Helper()

	if len(actual) != len(expected) {
		t.Fatalf("len(Assets) = %d, want %d: %#v", len(actual), len(expected), actual)
	}

	for index, expectedAsset := range expected {
		actualAsset := actual[index]
		if actualAsset.URL != expectedAsset.URL {
			t.Fatalf("Assets[%d].URL = %q, want %q", index, actualAsset.URL, expectedAsset.URL)
		}
		if actualAsset.Type != expectedAsset.Type {
			t.Fatalf("Assets[%d].Type = %q, want %q", index, actualAsset.Type, expectedAsset.Type)
		}
		if actualAsset.StatusCode != expectedAsset.StatusCode {
			t.Fatalf("Assets[%d].StatusCode = %d, want %d", index, actualAsset.StatusCode, expectedAsset.StatusCode)
		}
		if actualAsset.SizeBytes != expectedAsset.SizeBytes {
			t.Fatalf("Assets[%d].SizeBytes = %d, want %d", index, actualAsset.SizeBytes, expectedAsset.SizeBytes)
		}
		if actualAsset.Error != expectedAsset.Error {
			t.Fatalf("Assets[%d].Error = %q, want %q", index, actualAsset.Error, expectedAsset.Error)
		}
	}
}

func assertSEO(t *testing.T, actual analyzeSEOReport, expected analyzeSEOReport) {
	t.Helper()

	if actual.HasTitle != expected.HasTitle {
		t.Fatalf("SEO.HasTitle = %t, want %t", actual.HasTitle, expected.HasTitle)
	}
	if actual.Title != expected.Title {
		t.Fatalf("SEO.Title = %q, want %q", actual.Title, expected.Title)
	}
	if actual.HasDescription != expected.HasDescription {
		t.Fatalf("SEO.HasDescription = %t, want %t", actual.HasDescription, expected.HasDescription)
	}
	if actual.Description != expected.Description {
		t.Fatalf("SEO.Description = %q, want %q", actual.Description, expected.Description)
	}
	if actual.HasH1 != expected.HasH1 {
		t.Fatalf("SEO.HasH1 = %t, want %t", actual.HasH1, expected.HasH1)
	}
}

func assertRequestIntervals(t *testing.T, requestTimes []time.Time, expectedInterval time.Duration) {
	t.Helper()

	if len(requestTimes) < 2 {
		t.Fatalf("len(requestTimes) = %d, want at least 2", len(requestTimes))
	}

	const timerTolerance = 5 * time.Millisecond
	minInterval := expectedInterval - timerTolerance
	for index := 1; index < len(requestTimes); index++ {
		actualInterval := requestTimes[index].Sub(requestTimes[index-1])
		if actualInterval < minInterval {
			t.Fatalf("request interval %d = %s, want at least %s", index, actualInterval, minInterval)
		}
	}
}
