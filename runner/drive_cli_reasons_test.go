package main

import (
	"strings"
	"testing"
)

func TestNotADrivePathReasonNamesTheAcceptedForms(t *testing.T) {
	reference := notADrivePathReason("drive/24513")
	if !strings.HasPrefix(reference, "drive/24513: ") || !strings.Contains(reference, "drive pull") {
		t.Fatalf("an unknown reference names the pull: %q", reference)
	}
	other := notADrivePathReason("../etc/passwd")
	for _, form := range []string{"not a path of the drive: ../etc/passwd", "/workspace", "drivespaces/<mount>/<path>", "drive/<id>"} {
		if !strings.Contains(other, form) {
			t.Fatalf("missing %q in %q", form, other)
		}
	}
}
