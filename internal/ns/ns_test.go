package ns_test

import (
	"testing"

	"github.com/mmcdole/gofeed/v2/internal/ns"
)

func TestNormalizeURI(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"http://www.w3.org/2005/Atom", "www.w3.org/2005/atom"},
		{"https://www.w3.org/2005/Atom/", "www.w3.org/2005/atom"},
		{"  HTTPS://PURL.ORG/DC/ELEMENTS/1.1///  ", "purl.org/dc/elements/1.1"},
		{"urn:example:custom", "urn:example:custom"},
	}
	for _, tc := range tests {
		if got := ns.NormalizeURI(tc.in); got != tc.want {
			t.Errorf("NormalizeURI(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeXMLSpace(t *testing.T) {
	if got := ns.NormalizeXMLSpace("xml"); got != ns.XMLNamespace {
		t.Fatalf("NormalizeXMLSpace(xml) = %q, want %q", got, ns.XMLNamespace)
	}
	if got := ns.NormalizeXMLSpace("http://example.com"); got != "http://example.com" {
		t.Fatalf("NormalizeXMLSpace(other) = %q", got)
	}
}

func TestCanonicalPrefixAndChecks(t *testing.T) {
	tests := []struct {
		uri  string
		want string
	}{
		{"http://search.yahoo.com/mrss/", "media"},
		{"https://search.yahoo.com/MRSS", "media"},
		{"http://www.itunes.com/DTDs/Podcast-1.0.dtd", "itunes"},
		{"http://purl.org/dc/elements/1.1", "dc"},
		{"http://creativecommons.org/ns#", "cc"},
		{ns.XMLNamespace, "xml"},
		{"https://example.com/custom", ""},
	}
	for _, tc := range tests {
		if got := ns.CanonicalPrefix(tc.uri); got != tc.want {
			t.Errorf("CanonicalPrefix(%q) = %q, want %q", tc.uri, got, tc.want)
		}
		if got := ns.IsCanonicalNamespace(tc.uri); got != (tc.want != "") {
			t.Errorf("IsCanonicalNamespace(%q) = %v, want %v", tc.uri, got, tc.want != "")
		}
	}

	if !ns.IsCanonicalPrefix("DC") || !ns.IsCanonicalPrefix(" media ") {
		t.Fatal("IsCanonicalPrefix should be case- and whitespace-insensitive")
	}
	if ns.IsCanonicalPrefix("custom") || ns.IsCanonicalPrefix("image") {
		t.Fatal("non-canonical prefixes should return false")
	}
}
