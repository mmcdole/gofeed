package gofeed

import (
	"bytes"
	"io"
	"strings"

	"github.com/mmcdole/gofeed/internal/shared"
	xpp "github.com/mmcdole/goxpp/v2"
)

// FeedType represents one of the possible feed
// types that we can detect.
type FeedType int

const (
	// FeedTypeUnknown represents a feed that could not have its
	// type determiend.
	FeedTypeUnknown FeedType = iota
	// FeedTypeAtom repesents an Atom feed
	FeedTypeAtom
	// FeedTypeRSS represents an RSS feed
	FeedTypeRSS
	// FeedTypeJSON represents a JSON feed
	FeedTypeJSON
)

// DetectFeedType attempts to determine the type of feed by looking for an XML
// root element or the start of a JSON object within the leading detection
// window. It does not validate the entire document; the selected format parser
// performs full validation. It returns FeedTypeUnknown when the reader fails
// before the type can be determined.
func DetectFeedType(feed io.Reader) FeedType {
	buf := make([]byte, detectionPeekSize)
	n, err := io.ReadFull(feed, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return FeedTypeUnknown
	}
	return detectFeedType(buf[:n], "")
}

func detectFeedType(data []byte, contentType string) FeedType {
	if isJSONPrefix(data) {
		return FeedTypeJSON
	}

	p := shared.NewXMLParser(shared.NewXMLReader(bytes.NewReader(data), contentType))
	for {
		event, err := p.Next()
		if err != nil {
			return FeedTypeUnknown
		}
		switch event {
		case xpp.Text:
			if strings.TrimSpace(p.Text()) != "" {
				return FeedTypeUnknown
			}
		case xpp.StartTag:
			switch strings.ToLower(p.Name()) {
			case "rdf", "rss":
				return FeedTypeRSS
			case "feed":
				return FeedTypeAtom
			default:
				return FeedTypeUnknown
			}
		case xpp.EndDocument:
			return FeedTypeUnknown
		}
	}
}

// isJSONPrefix reports whether data begins with a JSON object, allowing a
// single optional leading UTF-8 BOM and ASCII whitespace (RFC 8259).
func isJSONPrefix(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = bytes.TrimLeft(data, " \r\n\t")
	return len(data) > 0 && data[0] == '{'
}
