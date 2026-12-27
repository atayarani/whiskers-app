package vault

import (
	"bytes"
	"testing"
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
