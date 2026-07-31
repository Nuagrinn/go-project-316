package crawler

import (
	"net/http"
	"time"
)

const (
	statusOK    = "ok"
	statusError = "error"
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
