package tree

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Markdown files on disk are the source of truth: a top-level page named
// static that predates the reservation must still load and stay editable.
func TestTreeService_ExistingRootStaticPage_StaysEditableAndSortable(t *testing.T) {
	svc, tmpDir := newLoadedService(t)

	if err := os.MkdirAll(filepath.Join(tmpDir, "root"), 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "root", "static.md"), []byte("# Static\n"), 0o644); err != nil {
		t.Fatalf("write static.md: %v", err)
	}
	if err := svc.ReconstructTreeFromFS(); err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	page, err := svc.FindPageByRoutePath("static")
	if err != nil {
		t.Fatalf("existing static page not loaded: %v", err)
	}

	content := "# Static\n\nedited\n"
	if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: page.ID, Title: "Static files", Slug: "static", Content: &content, ExpectedVersion: VersionUnchecked}); err != nil {
		t.Fatalf("UpdateNode on existing static page: %v", err)
	}

	otherID, err := svc.CreateNode("system", nil, "Other", "other", ptrKind(NodeKindPage))
	if err != nil {
		t.Fatalf("CreateNode other: %v", err)
	}
	if err := svc.SortPages("root", []string{*otherID, page.ID}); err != nil {
		t.Fatalf("reorder existing static page within root: %v", err)
	}
	if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: page.ID, Title: "Static files", Slug: "Static", ExpectedVersion: VersionUnchecked}); err != nil {
		t.Fatalf("case-only rename of existing static page: %v", err)
	}
}

// testRootReservedSlugs are the names the tree tests reserve directly under the
// root (newLoadedService). The tree does not own them: production injects
// httpinternal.ReservedTopLevelSegments from the composition root.
var testRootReservedSlugs = []string{
	"static", "e", "edit", "api", "branding", "users", "user", "login", "history", "settings",
	"p", "forgot-password", "reset-password", "accept-invite",
}

func TestTreeService_RootReservedSlugs_RejectedAtRootAllowedBelow(t *testing.T) {
	for _, slug := range testRootReservedSlugs {
		t.Run(slug, func(t *testing.T) {
			svc, _ := newLoadedService(t)
			docsID, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection))
			if err != nil {
				t.Fatalf("CreateNode docs: %v", err)
			}

			for _, variant := range []string{slug, strings.ToUpper(slug[:1]) + slug[1:], strings.ToUpper(slug)} {
				if _, err := svc.CreateNode("system", nil, "Top", variant, ptrKind(NodeKindPage)); !errors.Is(err, ErrSlugReserved) {
					t.Fatalf("CreateNode(%q) at root: got %v, want ErrSlugReserved", variant, err)
				}
			}
			nestedID, err := svc.CreateNode("system", docsID, "Nested", slug, ptrKind(NodeKindPage))
			if err != nil {
				t.Fatalf("CreateNode(%q) under docs: %v", slug, err)
			}

			otherID, err := svc.CreateNode("system", nil, "Other", "other", ptrKind(NodeKindPage))
			if err != nil {
				t.Fatalf("CreateNode other: %v", err)
			}
			if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: *otherID, Title: "Other", Slug: slug, ExpectedVersion: VersionUnchecked}); !errors.Is(err, ErrSlugReserved) {
				t.Fatalf("rename to %q at root: got %v, want ErrSlugReserved", slug, err)
			}
			if err := svc.MoveNode("system", *nestedID, "root", VersionUnchecked); !errors.Is(err, ErrSlugReserved) {
				t.Fatalf("move %q to root: got %v, want ErrSlugReserved", slug, err)
			}

			if _, err := svc.EnsurePagePath("system", slug+"/child", "Child", ptrKind(NodeKindPage)); !errors.Is(err, ErrSlugReserved) {
				t.Fatalf("EnsurePagePath(%s/child): got %v, want ErrSlugReserved", slug, err)
			}
			if _, err := svc.EnsurePagePath("system", "guide/"+slug, "Nested", ptrKind(NodeKindPage)); err != nil {
				t.Fatalf("EnsurePagePath(guide/%s): %v", slug, err)
			}

			if lookup, err := svc.LookupPagePath(slug + "/child"); err != nil || lookup.CanCreate {
				t.Fatalf("LookupPagePath(%s/child): CanCreate = %v, err = %v; want not creatable", slug, lookup != nil && lookup.CanCreate, err)
			}
			if lookup, err := svc.LookupPagePath("manual/" + slug); err != nil || !lookup.CanCreate {
				t.Fatalf("LookupPagePath(manual/%s): CanCreate = %v, err = %v; want creatable", slug, lookup != nil && lookup.CanCreate, err)
			}
		})
	}
}

// Pages that predate a reservation still load from disk. At the top level the
// SPA or server route shadows them, so reconstruct warns; below it they are
// ordinary pages and load silently. The store comes from NewTreeService, so
// the test also fails when the tree hands its store a different SlugService.
func TestNodeStore_ReconstructTreeFromFS_LoadsRootReservedSlugsAndWarnsAtRoot(t *testing.T) {
	tmp := t.TempDir()
	store := NewTreeService(tmp, NewSlugService(testRootReservedSlugs)).store
	var logs bytes.Buffer
	store.log = slog.New(slog.NewTextHandler(&logs, nil))

	mustWriteFile(t, filepath.Join(tmp, "root", "settings.md"), "# Settings", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "history", "index.md"), "# History", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "index.md"), "# Docs", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "settings.md"), "# Nested settings", 0o644)
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "login", "index.md"), "# Nested login", 0o644)
	// index and assets stay reserved at every level.
	mustWriteFile(t, filepath.Join(tmp, "root", "docs", "assets.md"), "# Assets", 0o644)

	root, err := store.ReconstructTreeFromFS()
	if err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}

	findChildBySlug(t, root, "settings")
	findChildBySlug(t, root, "history")
	docs := findChildBySlug(t, root, "docs")
	findChildBySlug(t, docs, "settings")
	findChildBySlug(t, docs, "login")
	if got := slugs(docs.Children); len(got) != 2 {
		t.Fatalf("docs children = %v, want settings and login only (assets is reserved everywhere)", got)
	}

	var warnings []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "level=WARN") && strings.Contains(line, "reserved at the top level") {
			warnings = append(warnings, line)
		}
	}
	if len(warnings) != 2 {
		t.Fatalf("got %d top-level reservation warnings, want 2 (settings.md, history/):\n%s", len(warnings), logs.String())
	}
	for _, w := range warnings {
		if strings.Contains(w, "docs") {
			t.Fatalf("nested page warned as top-level reserved: %s", w)
		}
	}
}

// Case variants of a route name are reserved at the root for every way a page
// gets a slug there, not only for create.
func TestTreeService_RootReservedSlugs_CaseVariantsRejectedOnEveryEntryPath(t *testing.T) {
	for _, variant := range []string{"Settings", "SETTINGS", "sEtTiNgS"} {
		t.Run(variant, func(t *testing.T) {
			svc, _ := newLoadedService(t)
			docsID, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection))
			if err != nil {
				t.Fatalf("CreateNode docs: %v", err)
			}
			nestedID, err := svc.CreateNode("system", docsID, "Nested", variant, ptrKind(NodeKindPage))
			if err != nil {
				t.Fatalf("CreateNode(%q) under docs: %v", variant, err)
			}
			otherID, err := svc.CreateNode("system", nil, "Other", "other", ptrKind(NodeKindPage))
			if err != nil {
				t.Fatalf("CreateNode other: %v", err)
			}

			if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: *otherID, Title: "Other", Slug: variant, ExpectedVersion: VersionUnchecked}); !errors.Is(err, ErrSlugReserved) {
				t.Fatalf("rename to %q at root: got %v, want ErrSlugReserved", variant, err)
			}
			if err := svc.MoveNode("system", *nestedID, "root", VersionUnchecked); !errors.Is(err, ErrSlugReserved) {
				t.Fatalf("move %q to root: got %v, want ErrSlugReserved", variant, err)
			}
			if err := svc.MoveNodeToPosition("system", *nestedID, "", VersionUnchecked, 0); !errors.Is(err, ErrSlugReserved) {
				t.Fatalf("move %q to root position 0: got %v, want ErrSlugReserved", variant, err)
			}
			if _, err := svc.EnsurePagePath("system", variant+"/child", "Child", ptrKind(NodeKindPage)); !errors.Is(err, ErrSlugReserved) {
				t.Fatalf("EnsurePagePath(%s/child): got %v, want ErrSlugReserved", variant, err)
			}
			if lookup, err := svc.LookupPagePath(variant); err != nil || lookup.CanCreate {
				t.Fatalf("LookupPagePath(%s): CanCreate = %v, err = %v; want not creatable", variant, lookup != nil && lookup.CanCreate, err)
			}
			if got := NewSlugService(testRootReservedSlugs).GenerateUniqueChildSlug(svc.GetTree(), "", variant); got != "settings-1" {
				t.Fatalf("GenerateUniqueChildSlug(root, %q) = %q, want settings-1", variant, got)
			}
		})
	}
}

// A legacy top-level page keeps working where it is. Moving it away is fine,
// but once it has left the root it is a new arrival there and the reservation
// applies, so it cannot come back under the same slug.
func TestTreeService_LegacyRootReservedPage_MovesAndChildren(t *testing.T) {
	svc, tmpDir := newLoadedService(t)
	mustWriteFile(t, filepath.Join(tmpDir, "root", "settings", "index.md"), "# Settings", 0o644)
	mustWriteFile(t, filepath.Join(tmpDir, "root", "docs", "index.md"), "# Docs", 0o644)
	mustWriteFile(t, filepath.Join(tmpDir, "root", "a.md"), "# A", 0o644)
	if err := svc.ReconstructTreeFromFS(); err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}
	legacy, err := svc.FindPageByRoutePath("settings")
	if err != nil {
		t.Fatalf("legacy settings section not loaded: %v", err)
	}
	docs, err := svc.FindPageByRoutePath("docs")
	if err != nil {
		t.Fatalf("docs not loaded: %v", err)
	}

	// Children below a legacy top-level page can be created by both entry paths.
	if _, err := svc.CreateNode("system", &legacy.ID, "Child", "child", ptrKind(NodeKindPage)); err != nil {
		t.Fatalf("CreateNode under legacy settings: %v", err)
	}
	if _, err := svc.EnsurePagePath("system", "settings/other", "Other", ptrKind(NodeKindPage)); err != nil {
		t.Fatalf("EnsurePagePath(settings/other) under legacy settings: %v", err)
	}
	if lookup, err := svc.LookupPagePath("settings/third"); err != nil || !lookup.CanCreate {
		t.Fatalf("LookupPagePath(settings/third): CanCreate = %v, err = %v; want creatable", lookup != nil && lookup.CanCreate, err)
	}
	// Renaming it to a different route name is a new reservation hit.
	if err := svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: legacy.ID, Title: "Settings", Slug: "history", ExpectedVersion: VersionUnchecked}); !errors.Is(err, ErrSlugReserved) {
		t.Fatalf("rename legacy settings to history: got %v, want ErrSlugReserved", err)
	}

	if err := svc.MoveNode("system", legacy.ID, docs.ID, VersionUnchecked); err != nil {
		t.Fatalf("move legacy settings into docs: %v", err)
	}
	if err := svc.MoveNode("system", legacy.ID, "root", VersionUnchecked); !errors.Is(err, ErrSlugReserved) {
		t.Fatalf("move settings back to root: got %v, want ErrSlugReserved", err)
	}
	if _, err := svc.FindPageByRoutePath("docs/settings/child"); err != nil {
		t.Fatalf("subtree did not stay under docs after the rejected move: %v", err)
	}
}
