package crawler

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
)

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

func isInternalURL(rawURL string, rootHost string) bool {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return false
	}

	return strings.EqualFold(parsedURL.Host, rootHost)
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

func statusFromHTTPStatus(statusCode int) string {
	if statusCode >= http.StatusOK && statusCode < http.StatusBadRequest {
		return statusOK
	}

	return statusError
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
