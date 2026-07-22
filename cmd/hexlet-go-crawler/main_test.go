package main

import (
	"bytes"
	"context"
	"testing"

	"code/crawler"
)

func TestRunPrintsJSONAsIs(t *testing.T) {
	originalAnalyze := analyze
	t.Cleanup(func() {
		analyze = originalAnalyze
	})

	expectedJSON := []byte(`{"root_url":"https://example.com","pages":[]}`)
	analyze = func(_ context.Context, opts crawler.Options) ([]byte, error) {
		if opts.URL != "https://example.com" {
			t.Fatalf("opts.URL = %q, want %q", opts.URL, "https://example.com")
		}
		if opts.HTTPClient == nil {
			t.Fatal("opts.HTTPClient is nil")
		}

		return expectedJSON, nil
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := run([]string{"https://example.com"}, &stdout, &stderr)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, want 0", exitCode)
	}
	if stdout.String() != string(expectedJSON)+"\n" {
		t.Fatalf("stdout = %q, want %q", stdout.String(), string(expectedJSON)+"\n")
	}
	if stderr.String() != "" {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}
