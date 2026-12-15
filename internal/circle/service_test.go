package circle

import "testing"

func TestCodes(t *testing.T) {
	code, err := newCode()
	if err != nil || len(code) != codeLength || normalizeCode(code) != code {
		t.Fatalf("code %q: %v", code, err)
	}
	if got := normalizeCode(" abcde-o1il0 "); got != "ABCDE01110" {
		t.Fatalf("got %q", got)
	}
}
