package vault

import (
	"bytes"
	"errors"
	"testing"
)

func TestFileCaptureFields(t *testing.T) {
	const header = "---\r\nurl: https://docs.example/record\r\ncustom: 'keep' # comment\r\n"
	const tail = "---\r\nManaged text.\r\n<!-- /llm-managed -->\r\nPrivate notes  \r\nNo final newline"
	got, err := fileCaptureFields([]byte(header+tail), []string{"reference"})
	want := header + "tags: [\"reference\"]\r\n" + tail
	if err != nil || !bytes.Equal(got, []byte(want)) {
		t.Fatalf("unexpected filed bytes: %q (%v)", got, err)
	}
	if _, err := fileCaptureFields([]byte(want), []string{"reference"}); !errors.Is(err, ErrMoveConflict) {
		t.Fatalf("expected a conflict for an existing tags field, got %v", err)
	}
}
