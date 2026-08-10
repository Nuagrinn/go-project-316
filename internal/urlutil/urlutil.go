package urlutil

import (
	"net"
	"net/url"
	"path"
	"strings"
)

// CanonicalHTTPURLString normalizes HTTP URLs used in crawler reports.
func CanonicalHTTPURLString(parsedURL *url.URL) string {
	canonicalURL := *parsedURL
	canonicalURL.Scheme = strings.ToLower(canonicalURL.Scheme)
	canonicalURL.Host = CanonicalHost(&canonicalURL)
	canonicalURL.Path = CanonicalPath(canonicalURL.Path)
	canonicalURL.RawPath = ""
	canonicalURL.Fragment = ""
	if canonicalURL.Path == "/" && canonicalURL.RawQuery == "" {
		canonicalURL.Path = ""
		canonicalURL.RawPath = ""
	}

	return canonicalURL.String()
}

// CanonicalPath cleans dot segments while preserving meaningful trailing slash.
func CanonicalPath(rawPath string) string {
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

// CanonicalHost lowercases host names and removes default HTTP(S) ports.
func CanonicalHost(parsedURL *url.URL) string {
	host := strings.ToLower(parsedURL.Hostname())
	if host == "" {
		return ""
	}

	port := parsedURL.Port()
	if port == "" || IsDefaultPort(parsedURL.Scheme, port) {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}

		return host
	}

	return net.JoinHostPort(host, port)
}

// IsDefaultPort reports whether the port is implied by the URL scheme.
func IsDefaultPort(scheme string, port string) bool {
	return (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
}
