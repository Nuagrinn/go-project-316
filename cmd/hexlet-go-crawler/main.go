package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"code/crawler"
)

const appName = "hexlet-go-crawler"

var analyze = crawler.Analyze

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout io.Writer, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "help" || args[0] == "h") {
		printHelp(stdout)
		return 0
	}

	opts := crawler.Options{
		Depth:       10,
		Retries:     1,
		Delay:       0,
		Timeout:     15 * time.Second,
		RPS:         0,
		Concurrency: 4,
		IndentJSON:  true,
		HTTPClient:  &http.Client{},
	}

	help := false
	flags := flag.NewFlagSet(appName, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.IntVar(&opts.Depth, "depth", opts.Depth, "crawl depth")
	flags.IntVar(&opts.Retries, "retries", opts.Retries, "number of retries for failed requests")
	flags.DurationVar(&opts.Delay, "delay", opts.Delay, "delay between requests (example: 200ms, 1s)")
	flags.DurationVar(&opts.Timeout, "timeout", opts.Timeout, "per-request timeout")
	flags.IntVar(&opts.RPS, "rps", opts.RPS, "limit requests per second (overrides delay)")
	flags.StringVar(&opts.UserAgent, "user-agent", "", "custom user agent")
	flags.IntVar(&opts.Concurrency, "workers", opts.Concurrency, "number of concurrent workers")
	flags.BoolVar(&help, "help", false, "show help")
	flags.BoolVar(&help, "h", false, "show help")
	flags.Usage = func() {
		printHelp(stderr)
	}

	if err := flags.Parse(args); err != nil {
		return 2
	}

	if help {
		printHelp(stdout)
		return 0
	}

	positionals := flags.Args()
	if len(positionals) != 1 {
		fmt.Fprintln(stderr, "error: expected exactly one URL")
		printHelp(stderr)
		return 1
	}

	opts.URL = positionals[0]

	data, err := analyze(context.Background(), opts)
	if len(data) > 0 {
		fmt.Fprintln(stdout, string(data))
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		if len(data) == 0 {
			return 1
		}
	}

	return 0
}

func printHelp(output io.Writer) {
	fmt.Fprintf(output, `NAME:
   hexlet-go-crawler - analyze a website structure

USAGE:
   hexlet-go-crawler [global options] command [command options] <url>

COMMANDS:
   help, h  Shows a list of commands or help for one command

GLOBAL OPTIONS:
   --depth value       crawl depth (default: 10)
   --retries value     number of retries for failed requests (default: 1)
   --delay value       delay between requests (example: 200ms, 1s) (default: 0s)
   --timeout value     per-request timeout (default: 15s)
   --rps value         limit requests per second (overrides delay) (default: 0)
   --user-agent value  custom user agent
   --workers value     number of concurrent workers (default: 4)
   --help, -h          show help
`)
}
