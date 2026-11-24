package pages_test

import (
	"context"
	"errors"
	"log/slog"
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
