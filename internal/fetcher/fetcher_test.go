package fetcher

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestFetchUsesProvidedClientAndReturnsContentLength(t *testing.T) {
	t.Parallel()

	const targetURL = "https://example.com/static/app.js"

	var actualMethod string
	var actualUserAgent string
	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			actualMethod = request.Method
			actualUserAgent = request.Header.Get("User-Agent")

			return responseWithContentLength(http.StatusOK, "console.log(1)", "123"), nil
		}),
	}

	result, err := Fetcher{
		Client: client,
		Options: Options{
			UserAgent: "crawler-test",
		},
	}.Fetch(context.Background(), http.MethodHead, targetURL)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}

	if actualMethod != http.MethodHead {
		t.Fatalf("method = %q, want %q", actualMethod, http.MethodHead)
	}
	if actualUserAgent != "crawler-test" {
		t.Fatalf("User-Agent = %q, want crawler-test", actualUserAgent)
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want %d", result.StatusCode, http.StatusOK)
	}
	if !result.HasContentLength {
		t.Fatal("HasContentLength = false, want true")
	}
	if result.ContentLength != 123 {
		t.Fatalf("ContentLength = %d, want 123", result.ContentLength)
	}
}

func TestFetchRetriesTemporaryStatusUntilSuccess(t *testing.T) {
	const targetURL = "https://example.com"

	requestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			requestCount++
			if requestCount == 1 {
				return responseWithStatus(http.StatusInternalServerError), nil
			}

			return responseWithStatus(http.StatusOK), nil
		}),
	}

	result, err := Fetcher{
		Client: client,
		Options: Options{
			Retries: 2,
		},
	}.Fetch(context.Background(), http.MethodGet, targetURL)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}

	if requestCount != 2 {
		t.Fatalf("requestCount = %d, want 2", requestCount)
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want %d", result.StatusCode, http.StatusOK)
	}
}

func TestFetchDoesNotRetryPermanentStatus(t *testing.T) {
	t.Parallel()

	requestCount := 0
	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			requestCount++

			return responseWithStatus(http.StatusNotFound), nil
		}),
	}

	result, err := Fetcher{
		Client: client,
		Options: Options{
			Retries: 3,
		},
	}.Fetch(context.Background(), http.MethodGet, "https://example.com/missing")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}

	if requestCount != 1 {
		t.Fatalf("requestCount = %d, want 1", requestCount)
	}
	if result.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want %d", result.StatusCode, http.StatusNotFound)
	}
}

func TestFetchReturnsTimeoutError(t *testing.T) {
	t.Parallel()

	client := &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			<-request.Context().Done()

			return nil, request.Context().Err()
		}),
	}

	_, err := Fetcher{
		Client: client,
		Options: Options{
			Timeout: 10 * time.Millisecond,
		},
	}.Fetch(context.Background(), http.MethodGet, "https://example.com")
	if err == nil {
		t.Fatal("Fetch() error is nil, want timeout")
	}
	if !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("Fetch() error = %q, want deadline exceeded", err.Error())
	}
}

func TestFetchReportsInvalidContentLength(t *testing.T) {
	t.Parallel()

	client := &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return responseWithContentLength(http.StatusOK, "body", "not-a-number"), nil
		}),
	}

	result, err := Fetcher{Client: client}.Fetch(context.Background(), http.MethodGet, "https://example.com")
	if err == nil {
		t.Fatal("Fetch() error is nil, want Content-Length parsing error")
	}
	if !strings.Contains(err.Error(), "parse Content-Length") {
		t.Fatalf("Fetch() error = %q, want Content-Length parsing error", err.Error())
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want %d", result.StatusCode, http.StatusOK)
	}
	if string(result.Body) != "body" {
		t.Fatalf("Body = %q, want body", result.Body)
	}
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
