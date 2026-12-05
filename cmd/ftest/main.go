package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mmcdole/gofeed/v2"
	"github.com/mmcdole/gofeed/v2/atom"
	"github.com/mmcdole/gofeed/v2/jsonfeed"
	"github.com/mmcdole/gofeed/v2/rss"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("ftest", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {
		fmt.Fprintln(out, "Usage: ftest [--type atom|rss|json|universal] <feed file or URL>")
		fmt.Fprintln(out, "  --type, -t  type of parser (default universal)")
		fmt.Fprintln(out, "  --help, -h  show help")
	}
	var feedType string
	flags.StringVar(&feedType, "type", "universal", "type of parser")
	flags.StringVar(&feedType, "t", "universal", "type of parser")
	if len(args) == 1 && args[0] == "help" {
		flags.Usage()
		return nil
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() == 0 {
		return errors.New("missing feed path or URL")
	}

	target := flags.Arg(0)
	var feed any
	var err error
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		feed, err = parseURL(ctx, feedType, target)
	} else {
		f, ferr := os.Open(target)
		if ferr != nil {
			return ferr
		}
		defer f.Close()
		feed, err = parseReader(feedType, f, "", "")
	}
	if err != nil {
		return err
	}

	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(feed)
}

func parseURL(ctx context.Context, feedType, rawURL string) (any, error) {
	if t := strings.ToLower(feedType); t == "" || t == "universal" {
		return gofeed.ParseURL(ctx, rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Gofeed/2")
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/xml, text/xml;q=0.9, */*;q=0.8")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &gofeed.HTTPError{StatusCode: resp.StatusCode, Status: resp.Status, URL: rawURL}
	}
	baseURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		baseURL = resp.Request.URL.String()
	}
	return parseReader(feedType, resp.Body, baseURL, resp.Header.Get("Content-Type"))
}

func parseReader(feedType string, r io.Reader, baseURL, contentType string) (any, error) {
	switch strings.ToLower(feedType) {
	case "rss", "r":
		return rss.NewParser().Parse(r, rss.WithBaseURL(baseURL), rss.WithContentType(contentType))
	case "atom", "a":
		return atom.NewParser().Parse(r, atom.WithBaseURL(baseURL), atom.WithContentType(contentType))
	case "json", "j":
		return jsonfeed.NewParser().Parse(r, jsonfeed.WithBaseURL(baseURL))
	default:
		return gofeed.Parse(r, gofeed.WithBaseURL(baseURL), gofeed.WithContentType(contentType))
	}
}
