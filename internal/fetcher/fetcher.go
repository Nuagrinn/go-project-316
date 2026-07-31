package fetcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	baseRetryDelay = 10 * time.Millisecond
	maxRetryDelay  = 2 * time.Second
)

// Limiter delays requests when the crawler has a global rate limit.
type Limiter interface {
	Wait(context.Context) error
}

// Options configures HTTP requests and retry behavior.
type Options struct {
	Retries   int
	Timeout   time.Duration
	UserAgent string
}

// Result contains the data needed by the crawler report.
type Result struct {
	StatusCode       int
	Body             []byte
	HasContentLength bool
	ContentLength    int64
}

// Fetcher performs HTTP requests through the client passed from the caller.
type Fetcher struct {
	Client  *http.Client
	Limiter Limiter
	Options Options
}

// Fetch performs an HTTP request with retries for temporary failures.
func (f Fetcher) Fetch(ctx context.Context, method string, pageURL string) (Result, error) {
	attempts := f.Options.Retries + 1
	if attempts < 1 {
		attempts = 1
	}

	client := f.Client
	if client == nil {
		client = &http.Client{}
	}

	var lastResult Result
	var lastErr error

	for attempt := 0; attempt < attempts; attempt++ {
		result, err := f.fetchOnce(ctx, client, method, pageURL)
		lastResult = result
		lastErr = err

		if err == nil && !ShouldRetryHTTPStatus(result.StatusCode) {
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
			if waitErr := waitBeforeRetry(ctx, attempt); waitErr != nil {
				return lastResult, waitErr
			}
		}
	}

	return lastResult, lastErr
}

func (f Fetcher) fetchOnce(ctx context.Context, client *http.Client, method string, pageURL string) (Result, error) {
	if f.Limiter != nil {
		if err := f.Limiter.Wait(ctx); err != nil {
			return Result{}, err
		}
	}

	requestCtx := ctx
	var cancel context.CancelFunc
	if f.Options.Timeout > 0 {
		requestCtx, cancel = context.WithTimeout(ctx, f.Options.Timeout)
		defer cancel()
	}

	request, err := http.NewRequestWithContext(requestCtx, method, pageURL, nil)
	if err != nil {
		return Result{}, fmt.Errorf("create request: %w", err)
	}
	if f.Options.UserAgent != "" {
		request.Header.Set("User-Agent", f.Options.UserAgent)
	}

	response, err := client.Do(request)
	if err != nil {
		return Result{}, normalizeRequestError(err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return Result{StatusCode: response.StatusCode}, err
	}

	hasContentLength, contentLength, err := responseContentLength(response)
	if err != nil {
		return Result{
			StatusCode: response.StatusCode,
			Body:       body,
		}, err
	}

	return Result{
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

func waitBeforeRetry(ctx context.Context, attempt int) error {
	timer := time.NewTimer(retryDelay(attempt))
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryDelay(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}

	delay := baseRetryDelay
	for i := 0; i < attempt; i++ {
		delay *= 2
		if delay >= maxRetryDelay {
			return maxRetryDelay
		}
	}

	return delay
}

// ShouldRetryHTTPStatus reports whether an HTTP status can be temporary.
func ShouldRetryHTTPStatus(statusCode int) bool {
	return statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError
}
