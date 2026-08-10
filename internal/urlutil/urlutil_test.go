package urlutil

import (
	"net/url"
	"testing"
)

func TestCanonicalHTTPURLString(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		rawURL string
		want   string
	}{
		{
			name:   "lowercase host remove default port and fragment",
			rawURL: "HTTP://EXAMPLE.TEST:80/a/../blog/#top",
			want:   "http://example.test/blog/",
		},
		{
			name:   "keep query and non default port",
			rawURL: "https://Example.test:8443/static/./app.js?v=1#bundle",
			want:   "https://example.test:8443/static/app.js?v=1",
		},
		{
			name:   "empty root path",
			rawURL: "https://Example.test:443/",
			want:   "https://example.test",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			parsedURL, err := url.Parse(tt.rawURL)
			if err != nil {
				t.Fatalf("url.Parse() error = %v", err)
			}

			if got := CanonicalHTTPURLString(parsedURL); got != tt.want {
				t.Fatalf("CanonicalHTTPURLString() = %q, want %q", got, tt.want)
			}
		})
	}
}
