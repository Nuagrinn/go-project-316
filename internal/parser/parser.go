package parser

import (
	"bytes"
	stdhtml "html"
	"net"
	"net/url"
	"path"
	"sort"
	"strings"

	nethtml "golang.org/x/net/html"
)

// SEO contains basic SEO metadata extracted from an HTML page.
type SEO struct {
	HasTitle       bool
	Title          string
	HasDescription bool
	Description    string
	HasH1          bool
}

// AssetReference describes a static asset referenced by a page.
type AssetReference struct {
	URL  string
	Type string
}

// Parse creates an HTML DOM tree from a page body.
func Parse(body []byte) *nethtml.Node {
	root, err := nethtml.Parse(bytes.NewReader(body))
	if err != nil {
		return nil
	}

	return root
}

// ExtractSEO returns title, meta description and h1 presence.
func ExtractSEO(root *nethtml.Node) SEO {
	var result SEO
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

// ExtractAssets returns deduplicated image, script and stylesheet references.
func ExtractAssets(pageURL string, root *nethtml.Node) []AssetReference {
	baseURL, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}

	assets := make([]AssetReference, 0)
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
	sortAssetReferences(assets)

	return assets
}

// ExtractHTTPLinks returns deduplicated absolute HTTP links from anchor tags.
func ExtractHTTPLinks(pageURL string, root *nethtml.Node) []string {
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

func assetFromNode(baseURL *url.URL, node *nethtml.Node) (AssetReference, bool) {
	switch node.Data {
	case "img":
		return assetReferenceFromAttribute(baseURL, node, "src", "image")
	case "script":
		return assetReferenceFromAttribute(baseURL, node, "src", "script")
	case "link":
		if !isStylesheetLink(node) {
			return AssetReference{}, false
		}

		return assetReferenceFromAttribute(baseURL, node, "href", "style")
	default:
		return AssetReference{}, false
	}
}

func assetReferenceFromAttribute(
	baseURL *url.URL,
	node *nethtml.Node,
	attributeName string,
	assetType string,
) (AssetReference, bool) {
	rawAssetURL := attributeValue(node, attributeName)
	assetURL, ok := absoluteHTTPURL(baseURL, rawAssetURL)
	if !ok {
		return AssetReference{}, false
	}

	return AssetReference{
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

func sortAssetReferences(references []AssetReference) {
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
