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
		if strings.ToLower(feedType) == "universal" || feedType == "" {
			feed, err = gofeed.ParseURL(context.Background(), target)
		} else {
			var body string
			body, err = fetchURL(target)
			if err == nil {
				feed, err = parseByType(feedType, body)
			}
		}
	} else {
		var data []byte
		data, err = os.ReadFile(target)
		if err == nil {
			feed, err = parseByType(feedType, string(data))
		}
	}
	if err != nil {
		return err
	}

	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(feed)
}

func parseByType(feedType, content string) (any, error) {
	switch strings.ToLower(feedType) {
	case "rss", "r":
		return rss.NewParser().Parse(strings.NewReader(content))
	case "atom", "a":
		return atom.NewParser().Parse(strings.NewReader(content))
	case "json", "j":
		return jsonfeed.NewParser().Parse(strings.NewReader(content))
	default:
		return gofeed.ParseString(content)
	}
}

func fetchURL(rawURL string) (string, error) {
	resp, err := http.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
