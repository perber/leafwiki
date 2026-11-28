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

func TestTreeService_CreateNode_RejectsRootReservedSlug(t *testing.T) {
	svc, _ := newLoadedService(t)

	for _, slug := range []string{"static", "Static"} {
		if _, err := svc.CreateNode("system", nil, "Static", slug, ptrKind(NodeKindPage)); !errors.Is(err, ErrSlugReserved) {
			t.Fatalf("CreateNode(%q) at root: expected ErrSlugReserved, got %v", slug, err)
		}
	}
}

func TestTreeService_CreateNode_AllowsRootReservedSlugBelowRoot(t *testing.T) {
	svc, _ := newLoadedService(t)

	docsID, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection))
	if err != nil {
		t.Fatalf("CreateNode docs: %v", err)
	}
	if _, err := svc.CreateNode("system", docsID, "Static", "static", ptrKind(NodeKindPage)); err != nil {
		t.Fatalf("CreateNode static under docs: %v", err)
	}
}

func TestTreeService_UpdateNode_RejectsRenameToRootReservedSlug(t *testing.T) {
	svc, _ := newLoadedService(t)

	id, err := svc.CreateNode("system", nil, "Files", "files", ptrKind(NodeKindPage))
	if err != nil {
		t.Fatalf("CreateNode: %v", err)
	}

	err = svc.UpdateNode(UpdateNodeInput{UserID: "system", ID: *id, Title: "Files", Slug: "static", ExpectedVersion: VersionUnchecked})
	if !errors.Is(err, ErrSlugReserved) {
		t.Fatalf("expected ErrSlugReserved, got %v", err)
	}
}

func TestTreeService_MoveNode_RejectsRootReservedSlugToRoot(t *testing.T) {
	svc, _ := newLoadedService(t)

	docsID, err := svc.CreateNode("system", nil, "Docs", "docs", ptrKind(NodeKindSection))
	if err != nil {
		t.Fatalf("CreateNode docs: %v", err)
	}
	staticID, err := svc.CreateNode("system", docsID, "Static", "static", ptrKind(NodeKindPage))
	if err != nil {
		t.Fatalf("CreateNode static: %v", err)
	}

	if err := svc.MoveNode("system", *staticID, "root", VersionUnchecked); !errors.Is(err, ErrSlugReserved) {
		t.Fatalf("expected ErrSlugReserved, got %v", err)
	}
}

func TestTreeService_EnsurePagePath_RejectsRootReservedFirstSegment(t *testing.T) {
	svc, _ := newLoadedService(t)

	if _, err := svc.EnsurePagePath("system", "static/child", "Child", ptrKind(NodeKindPage)); !errors.Is(err, ErrSlugReserved) {
		t.Fatalf("expected ErrSlugReserved, got %v", err)
	}
	if _, err := svc.EnsurePagePath("system", "docs/static", "Static", ptrKind(NodeKindPage)); err != nil {
		t.Fatalf("EnsurePagePath docs/static: %v", err)
	}
}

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

func TestTreeService_LookupPagePath_RootReservedSlugIsNotCreatable(t *testing.T) {
	svc, _ := newLoadedService(t)

	lookup, err := svc.LookupPagePath("static/child")
	if err != nil {
		t.Fatalf("LookupPagePath: %v", err)
	}
	if lookup.CanCreate {
		t.Fatal("expected static/child at the root not to be creatable")
	}

	lookup, err = svc.LookupPagePath("docs/static")
	if err != nil {
		t.Fatalf("LookupPagePath: %v", err)
	}
	if !lookup.CanCreate {
		t.Fatal("expected docs/static to be creatable")
	}
}

// testRootReservedSlugs pins every slug reserved directly under the root:
// each one is the first segment of a server or SPA route.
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

			for _, variant := range []string{slug, strings.ToUpper(slug)} {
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
// ordinary pages and load silently.
func TestNodeStore_ReconstructTreeFromFS_LoadsRootReservedSlugsAndWarnsAtRoot(t *testing.T) {
	tmp := t.TempDir()
	store := NewNodeStore(tmp)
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
