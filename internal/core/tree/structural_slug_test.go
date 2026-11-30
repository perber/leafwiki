package tree

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// index and assets have a meaning at every level (reservedSlugs), so the tree
// refuses them for every way a page gets a slug, not only the use cases that
// call IsValidSlug first.
func TestTreeService_StructuralSlugs_RejectedAtEveryLevel(t *testing.T) {
	for _, slug := range []string{"index", "Index", "INDEX", "assets", "Assets", "ASSETS"} {
		t.Run(slug, func(t *testing.T) {
			svc, _ := newLoadedService(t)
			docsID, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection))
			if err != nil {
				t.Fatalf("CreateNode docs: %v", err)
			}
			pageID, err := svc.CreateNode("system", docsID, "Page", "page", ptrKind(NodeKindPage))
			if err != nil {
				t.Fatalf("CreateNode page: %v", err)
			}

			for _, parent := range []struct {
				name string
				id   *string
			}{{name: "root", id: nil}, {name: "docs", id: docsID}} {
				_, err := svc.CreateNode("system", parent.id, "Structural", slug, ptrKind(NodeKindPage))
				if !errors.Is(err, ErrSlugStructural) {
					t.Fatalf("CreateNode(%q) under %s: got %v, want ErrSlugStructural", slug, parent.name, err)
				}
				// The use cases show IsValidSlug's message; the tree gives the same one.
				if want := NewSlugService(nil).IsValidSlug(slug).Error(); err.Error() != want {
					t.Fatalf("CreateNode(%q) under %s: message %q, want %q", slug, parent.name, err.Error(), want)
				}
			}
			if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: *pageID, Title: "Page", Slug: slug, ExpectedVersion: VersionUnchecked}); !errors.Is(err, ErrSlugStructural) {
				t.Fatalf("rename to %q under docs: got %v, want ErrSlugStructural", slug, err)
			}
			if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: *docsID, Title: "Docs", Slug: slug, ExpectedVersion: VersionUnchecked}); !errors.Is(err, ErrSlugStructural) {
				t.Fatalf("rename to %q at root: got %v, want ErrSlugStructural", slug, err)
			}
		})
	}
}

// A node whose slug is already structural (reconstruct skips such files, so
// only a caller that bypasses it can have one) keeps working where it is, but
// moving it is a new arrival under its new parent and is refused.
func TestTreeService_ExistingStructuralSlugNode_EditableButNotMovable(t *testing.T) {
	for _, slug := range []string{"index", "assets"} {
		t.Run(slug, func(t *testing.T) {
			svc, tmpDir := newLoadedService(t)
			docsID, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection))
			if err != nil {
				t.Fatalf("CreateNode docs: %v", err)
			}
			otherID, err := svc.CreateNode("system", nil, "Other", "other", ptrKind(NodeKindSection))
			if err != nil {
				t.Fatalf("CreateNode other: %v", err)
			}
			legacyID, err := svc.CreateNode("system", docsID, "Legacy", "legacy", ptrKind(NodeKindPage))
			if err != nil {
				t.Fatalf("CreateNode legacy: %v", err)
			}
			// Give the node the structural slug behind the tree's back, on disk too.
			if err := os.Rename(filepath.Join(tmpDir, "root", "docs", "legacy.md"), filepath.Join(tmpDir, "root", "docs", slug+".md")); err != nil {
				t.Fatalf("rename file: %v", err)
			}
			svc.getNodeByIDLocked(*legacyID).Slug = slug

			content := "# Legacy\n\nedited\n"
			if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: *legacyID, Title: "Legacy edited", Slug: slug, Content: &content, ExpectedVersion: VersionUnchecked}); err != nil {
				t.Fatalf("UpdateNode keeping slug %q: %v", slug, err)
			}
			if err := svc.MoveNode("system", *legacyID, *otherID, VersionUnchecked); !errors.Is(err, ErrSlugStructural) {
				t.Fatalf("move %q to other section: got %v, want ErrSlugStructural", slug, err)
			}
			if err := svc.MoveNodeToPosition("system", *legacyID, "", VersionUnchecked, 0); !errors.Is(err, ErrSlugStructural) {
				t.Fatalf("move %q to root position 0: got %v, want ErrSlugStructural", slug, err)
			}
		})
	}
}

// EnsurePagePath creates missing segments through the same write, so a
// structural segment anywhere in the path is refused.
func TestTreeService_EnsurePagePath_StructuralSegmentRejected(t *testing.T) {
	for _, p := range []string{"index", "Assets", "docs/index", "docs/assets/page", "new/INDEX"} {
		t.Run(p, func(t *testing.T) {
			svc, _ := newLoadedService(t)
			if _, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection)); err != nil {
				t.Fatalf("CreateNode docs: %v", err)
			}
			if _, err := svc.EnsurePagePath("system", p, "Page", ptrKind(NodeKindPage)); !errors.Is(err, ErrSlugStructural) {
				t.Fatalf("EnsurePagePath(%q): got %v, want ErrSlugStructural", p, err)
			}
		})
	}
}

// A node that already carries a structural slug still converts and sorts in
// place, and an ordinary node moves under a parent that holds such a node.
func TestTreeService_ExistingStructuralSlugNode_ConvertSortAndSiblingMove(t *testing.T) {
	svc, tmpDir := newLoadedService(t)
	docsID, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection))
	if err != nil {
		t.Fatalf("CreateNode docs: %v", err)
	}
	legacyID, err := svc.CreateNode("system", docsID, "Legacy", "legacy", ptrKind(NodeKindPage))
	if err != nil {
		t.Fatalf("CreateNode legacy: %v", err)
	}
	otherID, err := svc.CreateNode("system", docsID, "Other", "other", ptrKind(NodeKindPage))
	if err != nil {
		t.Fatalf("CreateNode other: %v", err)
	}
	moverID, err := svc.CreateNode("system", nil, "Mover", "mover", ptrKind(NodeKindPage))
	if err != nil {
		t.Fatalf("CreateNode mover: %v", err)
	}
	if err := os.Rename(filepath.Join(tmpDir, "root", "docs", "legacy.md"), filepath.Join(tmpDir, "root", "docs", "assets.md")); err != nil {
		t.Fatalf("rename file: %v", err)
	}
	svc.getNodeByIDLocked(*legacyID).Slug = "assets"

	if err := svc.SortPages(*docsID, []string{*otherID, *legacyID}); err != nil {
		t.Fatalf("SortPages with a structural sibling: %v", err)
	}
	if err := svc.MoveNode("system", *moverID, *docsID, VersionUnchecked); err != nil {
		t.Fatalf("move an ordinary page next to a structural sibling: %v", err)
	}
	if err := svc.ConvertNode("system", *legacyID, NodeKindSection, VersionUnchecked); err != nil {
		t.Fatalf("ConvertNode of a structural-slug page: %v", err)
	}
}
