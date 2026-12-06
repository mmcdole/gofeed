package dc_test

import (
	"reflect"
	"testing"

	"github.com/mmcdole/gofeed/v2/ext"
	"github.com/mmcdole/gofeed/v2/ext/dc"
)

func TestDecode(t *testing.T) {
	if _, ok := dc.Decode(nil); ok {
		t.Fatal("expected ok=false on nil")
	}
	unrelated := ext.Extensions{{Space: "https://unrelated.example/", Prefix: "dc", Name: "creator", Value: "Fake"}}
	if _, ok := dc.Decode(unrelated); ok {
		t.Fatal("unrelated URI with prefix 'dc' must not match canonical dc")
	}

	const ns = "https://purl.org/dc/elements/1.1/"
	fields := []string{
		"title", "creator", "author", "subject", "description", "publisher",
		"contributor", "date", "type", "format", "identifier", "source",
		"language", "relation", "coverage", "rights",
	}
	var exts ext.Extensions
	for _, f := range fields {
		exts = append(exts, ext.Element{Space: ns, Prefix: "dc", Name: f, Value: "v-" + f})
	}
	exts = append(exts, ext.Element{Space: "", Prefix: "dc", Name: "creator", Value: "undeclared"})
	exts = append(exts, ext.Element{Space: ns, Prefix: "dc", Name: "Creator", Value: "mixed-case"})

	d, ok := dc.Decode(exts)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if !reflect.DeepEqual(d.Creator, []string{"v-creator", "undeclared", "mixed-case"}) {
		t.Errorf("Creator = %v", d.Creator)
	}
	if !reflect.DeepEqual(d.Title, []string{"v-title"}) ||
		!reflect.DeepEqual(d.Rights, []string{"v-rights"}) ||
		!reflect.DeepEqual(d.Language, []string{"v-language"}) {
		t.Errorf("unexpected dc: %+v", d)
	}

	// Unrecognized or empty dc elements must return ok=false and never append "".
	if _, ok := dc.Decode(ext.Extensions{
		{Space: ns, Prefix: "dc", Name: "unknown", Value: "x"},
		{Space: ns, Prefix: "dc", Name: "creator", Value: ""},
	}); ok {
		t.Error("expected ok=false for unrecognized/empty dc elements")
	}
}
