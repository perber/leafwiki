package auth

import (
	"testing"

	"github.com/perber/wiki/internal/core/shared"
)

// Share links and other records store the creator's user ID and tell the
// public editor apart by PublicEditorID, so no generated user ID may ever
// take its form.
func TestPublicEditorID_GeneratedUserIDs_NeverMatchItsLength(t *testing.T) {
	for i := 0; i < 2000; i++ {
		id, err := shared.GenerateUniqueID()
		if err != nil {
			t.Fatalf("GenerateUniqueID: %v", err)
		}
		if len(id) >= len(PublicEditorID) {
			t.Fatalf("generated user ID %q is as long as PublicEditorID %q; the two could collide", id, PublicEditorID)
		}
	}
}
