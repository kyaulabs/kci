package clockwork

import "testing"

func TestEmptyLabel(t *testing.T) {
	if got := Label(""); got != "" {
		t.Fatalf("expected an empty label, got %q", got)
	}
}
