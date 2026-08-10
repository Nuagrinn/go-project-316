package parser

import (
	"reflect"
	"testing"
)

func TestExtractSEO(t *testing.T) {
	t.Parallel()

	root := Parse([]byte(`
		<html>
			<head>
				<title> Example &amp; Test </title>
				<meta name="description" content="Fast &amp; clear report">
			</head>
			<body>
				<h1>Welcome</h1>
			</body>
		</html>`))

	actual := ExtractSEO(root)
	expected := SEO{
		HasTitle:       true,
		Title:          "Example & Test",
		HasDescription: true,
		Description:    "Fast & clear report",
		HasH1:          true,
	}
	if actual != expected {
		t.Fatalf("ExtractSEO() = %#v, want %#v", actual, expected)
	}
}

func TestExtractSEOWhenTagsAreMissing(t *testing.T) {
	t.Parallel()

	root := Parse([]byte(`<html><head></head><body><p>No SEO tags</p></body></html>`))

	actual := ExtractSEO(root)
	if actual != (SEO{}) {
		t.Fatalf("ExtractSEO() = %#v, want empty SEO", actual)
	}
}

func TestExtractHTTPLinks(t *testing.T) {
	t.Parallel()

	root := Parse([]byte(`
		<html>
			<body>
				<a href="/about/../contact.html#team">contact</a>
				<a href="HTTP://EXAMPLE.TEST:80/contact.html#duplicate">duplicate</a>
				<a href="./news/../blog/">blog</a>
				<a href="https://cdn.example.test/app.js">external</a>
				<a href="">empty</a>
				<a href="#content">fragment</a>
				<a href="mailto:team@example.test">mail</a>
				<a href="javascript:void(0)">script</a>
				<a href=":bad">bad</a>
			</body>
		</html>`))

	actual := ExtractHTTPLinks("http://example.test/articles/index.html", root)
	expected := []string{
		"http://example.test/contact.html",
		"http://example.test/articles/blog/",
		"https://cdn.example.test/app.js",
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("ExtractHTTPLinks() = %#v, want %#v", actual, expected)
	}
}

func TestExtractAssets(t *testing.T) {
	t.Parallel()

	root := Parse([]byte(`
		<html>
			<head>
				<link rel="stylesheet" href="/static/app.css">
				<link rel="preload" href="/static/skip.css">
			</head>
			<body>
				<img src="/img/../static/logo.png#hero">
				<img src="HTTP://EXAMPLE.TEST:80/static/logo.png#duplicate">
				<script src="./static/app.js"></script>
				<script></script>
			</body>
		</html>`))

	actual := ExtractAssets("http://example.test/index.html", root)
	expected := []AssetReference{
		{
			URL:  "http://example.test/static/logo.png",
			Type: "image",
		},
		{
			URL:  "http://example.test/static/app.js",
			Type: "script",
		},
		{
			URL:  "http://example.test/static/app.css",
			Type: "style",
		},
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("ExtractAssets() = %#v, want %#v", actual, expected)
	}
}
