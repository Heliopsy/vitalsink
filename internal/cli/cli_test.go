package cli_test

import (
	"strings"
	"testing"
)

func TestHelpAndVersionNeedNoSettings(t *testing.T) {
	// A missing file makes loading the settings fail.
	t.Setenv("VITALSINK_ADMIN_URL_FILE", "/nonexistent")
	want := ok(t, "")
	for _, arg := range []string{"help", "-h", "--help"} {
		if got := ok(t, "", arg); got != want || !strings.HasPrefix(got, "usage: vitalsink") {
			t.Fatalf("%s: got %q", arg, got)
		}
	}
	if got := ok(t, "", "version"); !strings.HasPrefix(got, "vitalsink ") {
		t.Fatalf("got %q", got)
	}
}

func TestUnknownCommandSuggestsHelp(t *testing.T) {
	fails(t, "see: vitalsink help", "", "tennant")
	fails(t, "see: vitalsink help", "", "tenant", "ad")
}
