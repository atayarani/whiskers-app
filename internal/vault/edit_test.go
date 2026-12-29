package vault

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestEditRecordBody(t *testing.T) {
	const header = "---\nurl: https://docs.example/record\ncustom:   'keep'\n---"
	const body = "\n\nLegacy public description."
	private := "Private notes\n\n"
	updated, err := editRecord([]byte(header+body), nil, nil, &private)
	if want := header + body + "\n" + notesMarker + "\n" + private; err != nil || string(updated) != want {
		t.Fatalf("notes edit changed unrelated bytes: %q (%v)", updated, err)
	}
	blank := ""
	legacy := []byte("---\nurl: https://docs.example/record\nblurb: Legacy description\n---")
	cleared, err := editRecord(legacy, map[string]any{"blurb": ""}, &blank, nil)
	if err != nil || bytes.Contains(cleared, []byte("Legacy description")) || !bytes.HasSuffix(cleared, []byte("\n---")) {
		t.Fatalf("description did not clear the legacy fallback: %q (%v)", cleared, err)
	}
}

func TestHeaderKeepsEmojiReadable(t *testing.T) {
	for _, tc := range []struct{ header, want string }{
		{"a: \"🌱 Plants: \\\"all\\\"\"\n", "🌱 Plants"},
		{"a: 🌱\nb: [\"🌱 a, b\", '- 🌱']\n", "- 🌱"},
		{"a: \"\\\\U0001F331 🌱\"\n", `\\U0001F331 🌱`},        // the text \U0001F331, not an emoji
		{"a: 🌱\nb: plain \\U0001F331\n", `plain \U0001F331`}, // a restored emoji would change this value
	} {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(tc.header), &doc); err != nil {
			t.Fatal(err)
		}
		encoded, err := marshalHeader(&doc)
		if err != nil {
			t.Fatal(err)
		}
		var before, after map[string]any
		if yaml.Unmarshal([]byte(tc.header), &before) != nil || yaml.Unmarshal(encoded, &after) != nil || !reflect.DeepEqual(before, after) {
			t.Errorf("values changed:\n%s\n%s", tc.header, encoded)
		}
		if !strings.Contains(string(encoded), tc.want) {
			t.Errorf("want %q in %q", tc.want, encoded)
		}
	}
}
