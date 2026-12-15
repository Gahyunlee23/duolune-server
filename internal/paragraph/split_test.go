package paragraph

import "testing"

func TestNormalize(t *testing.T) {
	// decomposed Hangul and CRLF must hash like their composed LF form
	if got := Normalize("  한\r\n글 "); got != "한\n글" {
		t.Fatalf("got %q", got)
	}
}
