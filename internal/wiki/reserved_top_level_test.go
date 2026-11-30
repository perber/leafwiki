package wiki

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/perber/wiki/internal/core/tree"
	coreimporter "github.com/perber/wiki/internal/importer"
	"github.com/perber/wiki/internal/test_utils"
	wikipages "github.com/perber/wiki/internal/wiki/pages"
)

// The composition root hands one SlugService with the top-level URL namespace
// (httpinternal.ReservedTopLevelSegments) to the tree, the page use cases and
// the importer (ADR-0027). Each entry path below goes through a different
// holder of that instance, so a component that builds its own, structural-only
// SlugService fails here. settings is an SPA route, static a server route,
// edit a legacy reservation.
func TestWiki_ReservedTopLevelSegments_RejectedAtRootAllowedBelow(t *testing.T) {
	for _, slug := range []string{"settings", "static", "edit"} {
		t.Run(slug, func(t *testing.T) {
			w := createWikiTestInstance(t)
			t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
			section := tree.NodeKindSection
			docs := createPageForTest(t, w, "system", nil, "Docs", "docs", &section)
			notes := createPageForTest(t, w, "system", nil, "Notes", "notes", pageNodeKind())
			archive := createPageForTest(t, w, "system", nil, "Archive", "archive", &section)
			archived := createPageForTest(t, w, "system", &archive.ID, "Archived", slug, pageNodeKind())

			t.Run("create page use case", func(t *testing.T) {
				create := wikipages.NewCreatePageUseCase(w.tree, w.slug, w.newPageOrchestrator(), w.log, nil)
				if _, err := create.Execute(context.Background(), wikipages.CreatePageInput{UserID: "system", Title: "Top", Slug: slug, Kind: pageNodeKind()}); err == nil {
					t.Fatalf("CreatePage(%q) at root succeeded, want an error", slug)
				}
				if _, err := create.Execute(context.Background(), wikipages.CreatePageInput{UserID: "system", ParentID: &docs.ID, Title: "Nested", Slug: slug, Kind: pageNodeKind()}); err != nil {
					t.Fatalf("CreatePage(%q) under docs: %v", slug, err)
				}
			})

			t.Run("tree create", func(t *testing.T) {
				if _, err := w.tree.CreateNode("system", nil, "Top", slug, pageNodeKind()); !errors.Is(err, tree.ErrSlugReserved) {
					t.Fatalf("tree.CreateNode(%q) at root: got %v, want ErrSlugReserved", slug, err)
				}
			})

			t.Run("lookup page path", func(t *testing.T) {
				atRoot, err := w.tree.LookupPagePath(slug)
				if err != nil {
					t.Fatalf("LookupPagePath(%q): %v", slug, err)
				}
				if atRoot.CanCreate {
					t.Errorf("LookupPagePath(%q).CanCreate = true, want false", slug)
				}
				below, err := w.tree.LookupPagePath("docs/" + slug + "-x")
				if err != nil {
					t.Fatalf("LookupPagePath below docs: %v", err)
				}
				if !below.CanCreate {
					t.Errorf("LookupPagePath(%q).CanCreate = false, want true", "docs/"+slug+"-x")
				}
			})

			t.Run("rename", func(t *testing.T) {
				update := wikipages.NewUpdatePageUseCase(w.tree, w.slug, w.newPageOrchestrator(), w.log, nil)
				content := "# Notes"
				if _, err := update.Execute(context.Background(), wikipages.UpdatePageInput{UserID: "system", ID: notes.ID, Version: notes.Version(), Title: "Notes", Slug: slug, Content: &content}); err == nil {
					t.Fatalf("rename notes to %q at root succeeded, want an error", slug)
				}
				if err := w.tree.UpdateNode(tree.UpdateNodeInput{UserID: "system", ID: notes.ID, Title: "Notes", Slug: slug, ExpectedVersion: tree.VersionUnchecked}); !errors.Is(err, tree.ErrSlugReserved) {
					t.Fatalf("tree.UpdateNode rename to %q at root: got %v, want ErrSlugReserved", slug, err)
				}
			})

			t.Run("move", func(t *testing.T) {
				move := wikipages.NewMovePageUseCase(w.tree, w.newPageOrchestrator(), w.log, nil)
				if err := move.Execute(context.Background(), wikipages.MovePageInput{UserID: "system", ID: archived.ID, Version: archived.Version(), ParentID: "root"}); !errors.Is(err, tree.ErrSlugReserved) {
					t.Fatalf("move archive/%s to the root: got %v, want ErrSlugReserved", slug, err)
				}
			})

			t.Run("import plan", func(t *testing.T) {
				src := t.TempDir()
				// The unresolved wiki link hint is rewritten by the executor's
				// content transformer, which must use the planner's instance.
				files := map[string]string{
					slug + ".md":                       "# Imported\n\n[[" + slug + "/Missing]]\n",
					filepath.Join("guide", slug+".md"): "# Imported\n",
				}
				for rel, content := range files {
					if err := os.MkdirAll(filepath.Dir(filepath.Join(src, rel)), 0o755); err != nil {
						t.Fatalf("mkdir: %v", err)
					}
					if err := os.WriteFile(filepath.Join(src, rel), []byte(content), 0o644); err != nil {
						t.Fatalf("write %s: %v", rel, err)
					}
				}
				planner := coreimporter.NewPlanner(NewWikiImportAdapter(w), w.slug, w.storageDir)
				importerDir := filepath.Join(w.storageDir, ".importer")
				svc := coreimporter.NewImporterService(planner, coreimporter.NewPlanStore(filepath.Join(importerDir, "current-plan.json")), filepath.Join(importerDir, "workspaces"), 0)
				plan, err := svc.CreateImportPlanFromFolder(src, "")
				if err != nil {
					t.Fatalf("CreateImportPlanFromFolder: %v", err)
				}
				targets := map[string]bool{}
				for _, item := range plan.Items {
					targets[item.TargetPath] = true
				}
				for _, want := range []string{slug + "-1", "guide/" + slug} {
					if !targets[want] {
						t.Errorf("import plan targets = %v, want %q", targets, want)
					}
				}

				if _, err := svc.ExecuteCurrentPlan("system"); err != nil {
					t.Fatalf("ExecuteCurrentPlan: %v", err)
				}
				imported, err := w.tree.FindPageByRoutePath(slug + "-1")
				if err != nil {
					t.Fatalf("find imported %s-1: %v", slug, err)
				}
				if want := "[[" + slug + "-1/missing]]"; !strings.Contains(imported.Content, want) {
					t.Errorf("imported content = %q, want it to contain %q", imported.Content, want)
				}
			})
		})
	}
}

// The wiki's SlugService reserves exactly these names directly under the root
// (ADR-0027 moved the declaration; avatars joined it later). assets is a
// server segment too, but stays a structural name with its own error. A new
// top-level route extends this list.
func TestWiki_SlugService_RootReservedSet(t *testing.T) {
	w := createWikiTestInstance(t)
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(w.Close, t) })
	want := []string{
		"accept-invite", "api", "avatars", "branding", "e", "edit", "forgot-password", "history",
		"login", "p", "reset-password", "settings", "static", "user", "users",
	}
	if got := w.slug.RootReservedSlugs(); !slices.Equal(got, want) {
		t.Fatalf("RootReservedSlugs() = %v, want %v", got, want)
	}
	for _, structural := range []string{"assets", "index"} {
		if err := w.slug.IsValidSlug(structural); err == nil {
			t.Errorf("IsValidSlug(%q) = nil, want the structural-name error", structural)
		}
	}
}
