package pages_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/perber/wiki/internal/wiki/pages"
)

// rootReservedFixture holds a section "docs" with a page "draft" inside, and a
// top-level page "notes", for the use cases that give a page a slug.
type rootReservedFixture struct {
	deps  *testDeps
	docs  *tree.Page
	draft *tree.Page
	notes *tree.Page
}

func newRootReservedFixture(t *testing.T) *rootReservedFixture {
	t.Helper()
	deps := newTestDeps(t)
	create := pages.NewCreatePageUseCase(deps.tree, deps.slug, deps.orchestrator(), slog.Default(), nil)
	mustCreate := func(in pages.CreatePageInput) *tree.Page {
		t.Helper()
		out, err := create.Execute(context.Background(), in)
		if err != nil {
			t.Fatalf("create %q: %v", in.Slug, err)
		}
		return out.Page
	}
	docs := mustCreate(pages.CreatePageInput{UserID: "user1", Title: "Docs", Slug: "docs", Kind: sectionKind()})
	return &rootReservedFixture{
		deps:  deps,
		docs:  docs,
		draft: mustCreate(pages.CreatePageInput{UserID: "user1", ParentID: &docs.ID, Title: "Draft", Slug: "draft", Kind: pageKind()}),
		notes: mustCreate(pages.CreatePageInput{UserID: "user1", Title: "Notes", Slug: "notes", Kind: pageKind()}),
	}
}

func (f *rootReservedFixture) create(parentID *string, slug string) error {
	_, err := pages.NewCreatePageUseCase(f.deps.tree, f.deps.slug, f.deps.orchestrator(), slog.Default(), nil).
		Execute(context.Background(), pages.CreatePageInput{UserID: "user1", ParentID: parentID, Title: "Page", Slug: slug, Kind: pageKind()})
	return err
}

func (f *rootReservedFixture) copyTo(parentID *string, slug string) error {
	_, err := pages.NewCopyPageUseCase(f.deps.tree, f.deps.slug, f.deps.orchestrator(), f.deps.assets, slog.Default()).
		Execute(context.Background(), pages.CopyPageInput{UserID: "user1", SourcePageID: f.notes.ID, TargetParentID: parentID, Title: "Copy", Slug: slug})
	return err
}

func (f *rootReservedFixture) rename(page *tree.Page, slug string) error {
	content := "# Renamed"
	_, err := pages.NewUpdatePageUseCase(f.deps.tree, f.deps.slug, f.deps.orchestrator(), slog.Default(), nil).
		Execute(context.Background(), pages.UpdatePageInput{UserID: "user1", ID: page.ID, Version: page.Version(), Title: page.Title, Slug: slug, Content: &content, Kind: &page.Kind})
	return err
}

func (f *rootReservedFixture) moveDraftNamed(slug, parentID string) error {
	if err := f.rename(f.draft, slug); err != nil {
		return err
	}
	draft, err := f.deps.tree.GetPage(f.draft.ID)
	if err != nil {
		return err
	}
	return pages.NewMovePageUseCase(f.deps.tree, f.deps.orchestrator(), slog.Default(), nil).
		Execute(context.Background(), pages.MovePageInput{UserID: "user1", ID: draft.ID, Version: draft.Version(), ParentID: parentID})
}

func (f *rootReservedFixture) applyRefactor(page *tree.Page, in pages.RefactorPreviewInput) error {
	in.PageID = page.ID
	_, err := pages.NewApplyPageRefactorUseCase(f.deps.tree, f.deps.slug, f.deps.revision, f.deps.links, slog.Default(), nil).
		Execute(context.Background(), pages.RefactorApplyInput{UserID: "user1", Version: page.Version(), RefactorPreviewInput: in, RewriteLinks: true})
	return err
}

func (f *rootReservedFixture) previewRefactor(page *tree.Page, in pages.RefactorPreviewInput) error {
	in.PageID = page.ID
	_, err := pages.NewPreviewPageRefactorUseCase(f.deps.tree, f.deps.slug, f.deps.links, slog.Default()).Execute(context.Background(), in)
	return err
}

func (f *rootReservedFixture) ensurePath(path string) error {
	_, err := pages.NewEnsurePathUseCase(f.deps.tree, f.deps.slug, f.deps.orchestrator(), slog.Default()).
		Execute(context.Background(), pages.EnsurePathInput{UserID: "user1", TargetPath: path, TargetTitle: "Page", Kind: pageKind()})
	return err
}

// Route names are reserved only directly under the root. A use case that knows
// where the page lands reports a reserved slug as a field error, so the form
// shows it under the slug (or path) input; moving has no slug field and gets
// tree.ErrSlugReserved (page_slug_reserved). Below the root the same slug is fine.
func TestPageUseCases_RootReservedSlug_RejectedAtRootAllowedBelow(t *testing.T) {
	tests := []struct {
		name         string
		run          func(f *rootReservedFixture) error
		wantField    string // reserved slug reported as a field error on this field
		wantReserved bool   // reserved slug reported as tree.ErrSlugReserved
	}{
		{name: "create settings at root", run: func(f *rootReservedFixture) error { return f.create(nil, "settings") }, wantField: "slug"},
		{name: "create history at root", run: func(f *rootReservedFixture) error { return f.create(nil, "history") }, wantField: "slug"},
		{name: "create e at root", run: func(f *rootReservedFixture) error { return f.create(nil, "e") }, wantField: "slug"},
		{name: "create settings below root", run: func(f *rootReservedFixture) error { return f.create(&f.docs.ID, "settings") }},
		{name: "copy as settings to root", run: func(f *rootReservedFixture) error { return f.copyTo(nil, "settings") }, wantField: "slug"},
		{name: "copy as settings below root", run: func(f *rootReservedFixture) error { return f.copyTo(&f.docs.ID, "settings") }},
		{name: "rename to login at root", run: func(f *rootReservedFixture) error { return f.rename(f.notes, "login") }, wantField: "slug"},
		{name: "rename to login below root", run: func(f *rootReservedFixture) error { return f.rename(f.draft, "login") }},
		{name: "move history to root", run: func(f *rootReservedFixture) error { return f.moveDraftNamed("history", "root") }, wantReserved: true},
		{name: "move history between sections", run: func(f *rootReservedFixture) error { return f.moveDraftNamed("history", f.notes.ID) }},
		{name: "refactor preview: rename to settings at root", run: func(f *rootReservedFixture) error {
			return f.previewRefactor(f.notes, pages.RefactorPreviewInput{Kind: pages.RefactorKindRename, Title: "Settings", Slug: "settings"})
		}, wantField: "slug"},
		{name: "refactor preview: rename to settings below root", run: func(f *rootReservedFixture) error {
			return f.previewRefactor(f.draft, pages.RefactorPreviewInput{Kind: pages.RefactorKindRename, Title: "Settings", Slug: "settings"})
		}},
		{name: "refactor preview: move a settings page to root", run: func(f *rootReservedFixture) error {
			if err := f.rename(f.draft, "settings"); err != nil {
				return err
			}
			root := "root"
			return f.previewRefactor(f.draft, pages.RefactorPreviewInput{Kind: pages.RefactorKindMove, NewParentID: &root})
		}, wantReserved: true},
		{name: "refactor preview: move a settings page between sections", run: func(f *rootReservedFixture) error {
			if err := f.rename(f.draft, "settings"); err != nil {
				return err
			}
			return f.previewRefactor(f.draft, pages.RefactorPreviewInput{Kind: pages.RefactorKindMove, NewParentID: &f.notes.ID})
		}},
		{name: "ensure path under settings", run: func(f *rootReservedFixture) error { return f.ensurePath("settings/x") }, wantField: "path"},
		{name: "create Settings (capitalised) at root", run: func(f *rootReservedFixture) error { return f.create(nil, "Settings") }, wantField: "slug"},
		{name: "create static at root", run: func(f *rootReservedFixture) error { return f.create(nil, "static") }, wantField: "slug"},
		{name: "copy as HISTORY to root", run: func(f *rootReservedFixture) error { return f.copyTo(nil, "HISTORY") }, wantField: "slug"},
		{name: "refactor rename to settings at root", run: func(f *rootReservedFixture) error {
			return f.applyRefactor(f.notes, pages.RefactorPreviewInput{Kind: pages.RefactorKindRename, Title: "Settings", Slug: "settings", Content: &f.notes.Content})
		}, wantField: "slug"},
		{name: "refactor rename to settings below root", run: func(f *rootReservedFixture) error {
			return f.applyRefactor(f.draft, pages.RefactorPreviewInput{Kind: pages.RefactorKindRename, Title: "Settings", Slug: "settings", Content: &f.draft.Content})
		}},
		{name: "ensure path to a top-level route name", run: func(f *rootReservedFixture) error { return f.ensurePath("api") }, wantField: "path"},
		{name: "ensure path to a nested settings", run: func(f *rootReservedFixture) error { return f.ensurePath("docs/settings") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run(newRootReservedFixture(t))
			switch {
			case tc.wantField != "":
				assertRootReservedFieldError(t, err, tc.wantField)
			case tc.wantReserved:
				if !errors.Is(err, tree.ErrSlugReserved) {
					t.Fatalf("got %v, want tree.ErrSlugReserved", err)
				}
			case err != nil:
				t.Fatalf("got %v, want success", err)
			}
		})
	}
}

// giveDraftSlugBehindUseCases gives draft a structural slug the use cases and
// the tree would refuse, as a page that bypassed them would have it.
func (f *rootReservedFixture) giveDraftSlugBehindUseCases(t *testing.T, slug string) {
	t.Helper()
	node, err := f.deps.tree.FindPageByID(f.draft.ID)
	if err != nil {
		t.Fatalf("find draft: %v", err)
	}
	docsDir := filepath.Join(f.deps.storageDir, "root", "docs")
	if err := os.Rename(filepath.Join(docsDir, "draft.md"), filepath.Join(docsDir, slug+".md")); err != nil {
		t.Fatalf("rename draft file: %v", err)
	}
	node.Slug = slug
	if f.draft, err = f.deps.tree.GetPage(f.draft.ID); err != nil {
		t.Fatalf("reload draft: %v", err)
	}
}

// A page that already carries a structural slug cannot be moved anywhere. The
// move has no slug field, so it gets tree.ErrSlugStructural, which is not the
// top-level reservation: its message is IsValidSlug's.
func TestPageUseCases_MoveExistingStructuralSlugPage_RejectedAsStructural(t *testing.T) {
	tests := []struct {
		name string
		run  func(f *rootReservedFixture) error
	}{
		{name: "move to another section", run: func(f *rootReservedFixture) error {
			return pages.NewMovePageUseCase(f.deps.tree, f.deps.orchestrator(), slog.Default(), nil).
				Execute(context.Background(), pages.MovePageInput{UserID: "user1", ID: f.draft.ID, Version: f.draft.Version(), ParentID: f.notes.ID})
		}},
		{name: "move to root", run: func(f *rootReservedFixture) error {
			return pages.NewMovePageUseCase(f.deps.tree, f.deps.orchestrator(), slog.Default(), nil).
				Execute(context.Background(), pages.MovePageInput{UserID: "user1", ID: f.draft.ID, Version: f.draft.Version(), ParentID: "root"})
		}},
		{name: "refactor preview: move to another section", run: func(f *rootReservedFixture) error {
			return f.previewRefactor(f.draft, pages.RefactorPreviewInput{Kind: pages.RefactorKindMove, NewParentID: &f.notes.ID})
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newRootReservedFixture(t)
			f.giveDraftSlugBehindUseCases(t, "assets")
			err := tc.run(f)
			if !errors.Is(err, tree.ErrSlugStructural) {
				t.Fatalf("got %v, want tree.ErrSlugStructural", err)
			}
			if strings.Contains(err.Error(), "top level") || !strings.Contains(err.Error(), "slug 'assets' is reserved") {
				t.Fatalf("message = %q, want IsValidSlug's message without the top-level text", err)
			}
		})
	}
}

// assertRootReservedFieldError checks that err is a validation error with one
// field error on field whose message is the errors.json key the UI translates.
func assertRootReservedFieldError(t *testing.T, err error, field string) {
	t.Helper()
	var ve *sharederrors.ValidationErrors
	if !errors.As(err, &ve) {
		t.Fatalf("got %T %v, want a validation error on %s", err, err, field)
	}
	if len(ve.Errors) != 1 || ve.Errors[0].Field != field || ve.Errors[0].Message != "slug is reserved at the top level" {
		t.Fatalf("field errors = %+v, want one on %s with message %q", ve.Errors, field, "slug is reserved at the top level")
	}
}

// The refactor preview checks a rename slug where the page lands, so it rejects
// a rename to a top-level route name the same way apply does, and the rejected
// refactor leaves linking pages and the page itself untouched.
func TestPageRefactor_RenameToRootReservedSlug_PreviewAndApplyRejectWithoutRewritingLinks(t *testing.T) {
	f := newRootReservedFixture(t)
	refContent := "[Notes](/notes)"
	draft, err := f.deps.tree.GetPage(f.draft.ID)
	if err != nil {
		t.Fatalf("GetPage(draft): %v", err)
	}
	if _, err := pages.NewUpdatePageUseCase(f.deps.tree, f.deps.slug, f.deps.orchestrator(), slog.Default(), nil).
		Execute(context.Background(), pages.UpdatePageInput{UserID: "user1", ID: draft.ID, Version: draft.Version(), Title: draft.Title, Slug: draft.Slug, Content: &refContent, Kind: &draft.Kind}); err != nil {
		t.Fatalf("link draft to notes: %v", err)
	}

	in := pages.RefactorPreviewInput{PageID: f.notes.ID, Kind: pages.RefactorKindRename, Title: "Settings", Slug: "settings", Content: &f.notes.Content}
	_, err = pages.NewPreviewPageRefactorUseCase(f.deps.tree, f.deps.slug, f.deps.links, slog.Default()).Execute(context.Background(), in)
	assertRootReservedFieldError(t, err, "slug")

	assertRootReservedFieldError(t, f.applyRefactor(f.notes, in), "slug")
	after, err := f.deps.tree.GetPage(f.draft.ID)
	if err != nil {
		t.Fatalf("GetPage(draft) after apply: %v", err)
	}
	if after.Content != refContent {
		t.Fatalf("linking page content = %q after rejected refactor, want %q", after.Content, refContent)
	}
	if _, err := f.deps.tree.FindPageByRoutePath("notes"); err != nil {
		t.Fatalf("notes moved despite rejected refactor: %v", err)
	}
}

// A top-level page that predates the reservation can still be saved, retitled
// and case-renamed through the use case, the way the editor saves it.
func TestUpdatePageUseCase_LegacyRootReservedPage_StaysEditable(t *testing.T) {
	deps := newTestDeps(t)
	if err := os.MkdirAll(filepath.Join(deps.storageDir, "root"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(deps.storageDir, "root", "history.md"), []byte("# History\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := deps.tree.ReconstructTreeFromFS(); err != nil {
		t.Fatalf("ReconstructTreeFromFS: %v", err)
	}
	update := pages.NewUpdatePageUseCase(deps.tree, deps.slug, deps.orchestrator(), slog.Default(), nil)

	for _, step := range []struct{ title, slug string }{
		{"History", "history"},
		{"Project history", "history"},
		{"Project history", "History"},
	} {
		page, err := deps.tree.FindPageByRoutePath(strings.ToLower(step.slug))
		if err != nil {
			page, err = deps.tree.FindPageByRoutePath(step.slug)
		}
		if err != nil {
			t.Fatalf("find legacy page before %+v: %v", step, err)
		}
		content := "# " + step.title + "\n"
		if _, err := update.Execute(context.Background(), pages.UpdatePageInput{UserID: "user1", ID: page.ID, Version: page.Version(), Title: step.title, Slug: step.slug, Content: &content, Kind: &page.Kind}); err != nil {
			t.Fatalf("update legacy history page to %+v: %v", step, err)
		}
	}
}

// index and assets are refused at every level with IsValidSlug's message as a
// field error, not the top-level message: the use cases check IsValidSlug
// before the tree's ValidateSlugChange, which now also refuses them.
func TestPageUseCases_StructuralSlug_FieldErrorAtEveryLevel(t *testing.T) {
	tests := []struct {
		name  string
		slug  string
		field string
		run   func(f *rootReservedFixture) error
	}{
		{name: "create index at root", slug: "index", field: "slug", run: func(f *rootReservedFixture) error { return f.create(nil, "index") }},
		{name: "create Assets below root", slug: "Assets", field: "slug", run: func(f *rootReservedFixture) error { return f.create(&f.docs.ID, "Assets") }},
		{name: "copy as assets below root", slug: "assets", field: "slug", run: func(f *rootReservedFixture) error { return f.copyTo(&f.docs.ID, "assets") }},
		{name: "copy as INDEX to root", slug: "INDEX", field: "slug", run: func(f *rootReservedFixture) error { return f.copyTo(nil, "INDEX") }},
		{name: "rename to index below root", slug: "index", field: "slug", run: func(f *rootReservedFixture) error { return f.rename(f.draft, "index") }},
		{name: "rename to assets at root", slug: "assets", field: "slug", run: func(f *rootReservedFixture) error { return f.rename(f.notes, "assets") }},
		{name: "refactor preview: rename to index below root", slug: "index", field: "slug", run: func(f *rootReservedFixture) error {
			return f.previewRefactor(f.draft, pages.RefactorPreviewInput{Kind: pages.RefactorKindRename, Title: "Index", Slug: "index"})
		}},
		{name: "refactor apply: rename to assets below root", slug: "assets", field: "slug", run: func(f *rootReservedFixture) error {
			return f.applyRefactor(f.draft, pages.RefactorPreviewInput{Kind: pages.RefactorKindRename, Title: "Assets", Slug: "assets", Content: &f.draft.Content})
		}},
		{name: "ensure path to nested index", slug: "index", field: "path", run: func(f *rootReservedFixture) error { return f.ensurePath("docs/index") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run(newRootReservedFixture(t))
			var ve *sharederrors.ValidationErrors
			if !errors.As(err, &ve) {
				t.Fatalf("got %T %v, want a validation error on %s", err, err, tc.field)
			}
			if len(ve.Errors) != 1 || ve.Errors[0].Field != tc.field || !strings.Contains(ve.Errors[0].Message, "slug '"+tc.slug+"' is reserved") || strings.Contains(ve.Errors[0].Message, "top level") {
				t.Fatalf("field errors = %+v, want one on %s with IsValidSlug's message for %q", ve.Errors, tc.field, tc.slug)
			}
		})
	}
}
