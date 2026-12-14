package importer

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/perber/wiki/internal/core/tree"
)

func TestContentTransformer_TransformContent_TableDriven(t *testing.T) {
	tmp := t.TempDir()
	writeTmp(t, tmp, "Note.md", "# Note")
	writeTmp(t, tmp, "Three laws of motion.md", "# Three laws")
	writeTmp(t, tmp, "foo/bar.md", "# Bar")
	writeTmp(t, tmp, "Document.pdf", "pdf-bytes")
	writeTmp(t, tmp, "Image.png", "png-bytes")
	writeTmp(t, tmp, "img.png", "png-bytes")
	writeTmp(t, tmp, "obsidian_repo.png", "png-bytes")

	transformer := newContentTransformer(&PlanResult{
		Items: []PlanItem{
			{SourcePath: "Note.md", TargetPath: "note", Kind: tree.NodeKindPage},
			{SourcePath: "Three laws of motion.md", TargetPath: "three-laws-of-motion", Kind: tree.NodeKindPage},
			{SourcePath: "foo/bar.md", TargetPath: "foo/bar", Kind: tree.NodeKindPage},
		},
	}, tmp, 1234, newTestSlugService())

	page := &tree.Page{PageNode: &tree.PageNode{ID: "p1", Kind: tree.NodeKindPage}}
	wiki := &fakeExecWiki{}

	tests := []struct {
		name       string
		sourcePath string
		content    string
		want       string
	}{
		{
			name:       "normal markdown link",
			sourcePath: "docs/current.md",
			content:    "[Note](../Note.md)",
			want:       "[Note](/note)",
		},
		{
			name:       "markdown link with title",
			sourcePath: "docs/current.md",
			content:    "[Note](../Note.md \"Tooltip\")",
			want:       "[Note](/note \"Tooltip\")",
		},
		{
			name:       "wiki link",
			sourcePath: "docs/current.md",
			content:    "[[Note]]",
			want:       "[[Note]]",
		},
		{
			name:       "wiki link alias",
			sourcePath: "docs/current.md",
			content:    "[[Note|Alias]]",
			want:       "[[Note|Alias]]",
		},
		{
			name:       "wiki link path hint normalized to route path",
			sourcePath: "docs/current.md",
			content:    "[[foo/bar]]",
			want:       "[[foo/bar]]",
		},
		{
			name:       "wiki link path hint with alias normalized to route path",
			sourcePath: "docs/current.md",
			content:    "[[foo/bar|My Bar]]",
			want:       "[[foo/bar|My Bar]]",
		},
		{
			name:       "unresolved wiki link path hint is slugified",
			sourcePath: "docs/current.md",
			content:    "[[Unknown/Page]]",
			want:       "[[unknown/page]]",
		},
		{
			name:       "unresolved wiki link path hint with spaces is slugified",
			sourcePath: "docs/current.md",
			content:    "[[Research/Climate Change]]",
			want:       "[[research/climate-change]]",
		},
		{
			name:       "page embed drops embed marker (no transclusion support)",
			sourcePath: "docs/current.md",
			content:    "![[Note]]",
			want:       "[[Note]]",
		},
		{
			name:       "wiki link anchor",
			sourcePath: "docs/current.md",
			content:    "[[Note#Heading]]",
			want:       "[Note](/note#Heading)",
		},
		{
			name:       "wiki link anchor alias",
			sourcePath: "docs/current.md",
			content:    "[[Note#Heading|Alias]]",
			want:       "[Alias](/note#Heading)",
		},
		{
			name:       "wiki link block reference",
			sourcePath: "docs/current.md",
			content:    "[[Note#^block-id]]",
			want:       "[Note](/note#^block-id)",
		},
		{
			name:       "unresolved wiki link stays as wikilink",
			sourcePath: "docs/current.md",
			content:    "[[Missing Note]]",
			want:       "[[Missing Note]]",
		},
		{
			name:       "asset embed",
			sourcePath: "docs/current.md",
			content:    "![[../img.png]]",
			want:       "![img.png](/assets/p1/img.png)",
		},
		{
			name:       "non image wiki asset stays a link",
			sourcePath: "docs/current.md",
			content:    "[[../Document.pdf]]",
			want:       "[Document.pdf](/assets/p1/Document.pdf)",
		},
		{
			name:       "image wiki asset renders as image",
			sourcePath: "docs/current.md",
			content:    "[[../Image.png]]",
			want:       "![Image.png](/assets/p1/Image.png)",
		},
		{
			name:       "image wiki asset with underscore filename renders as image",
			sourcePath: "docs/current.md",
			content:    "![[../obsidian_repo.png]]",
			want:       "![obsidian_repo.png](/assets/p1/obsidian_repo.png)",
		},
		{
			name:       "relative markdown link",
			sourcePath: "docs/current.md",
			content:    "[Bar](../foo/bar.md)",
			want:       "[Bar](/foo/bar)",
		},
		{
			name:       "percent encoded markdown link",
			sourcePath: "docs/current.md",
			content:    "[Three laws](../Three%20laws%20of%20motion.md)",
			want:       "[Three laws](/three-laws-of-motion)",
		},
		{
			name:       "scheme relative url stays external",
			sourcePath: "docs/current.md",
			content:    "[CDN](//example.com/assets/note.md)",
			want:       "[CDN](//example.com/assets/note.md)",
		},
		{
			name:       "wiki link https url stays unchanged",
			sourcePath: "docs/current.md",
			content:    "[[https://example.com/page]]",
			want:       "[[https://example.com/page]]",
		},
		{
			name:       "wiki link scheme-relative url stays unchanged",
			sourcePath: "docs/current.md",
			content:    "[[//cdn.example.com/asset]]",
			want:       "[[//cdn.example.com/asset]]",
		},
		{
			name:       "inline code stays unchanged",
			sourcePath: "docs/current.md",
			content:    "`[[Note]]`",
			want:       "`[[Note]]`",
		},
		{
			name:       "fenced code stays unchanged",
			sourcePath: "docs/current.md",
			content:    "```md\n[x](../Note.md)\n```",
			want:       "```md\n[x](../Note.md)\n```",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, notes, err := transformer.TransformContent("editor", tt.sourcePath, page, tt.content, wiki)
			if err != nil {
				t.Fatalf("TransformContent err: %v", err)
			}
			if got != tt.want {
				t.Fatalf("TransformContent = %q, want %q", got, tt.want)
			}
			if len(notes) != 0 {
				t.Fatalf("TransformContent notes = %v, want none", notes)
			}
		})
	}
}

func TestContentTransformer_AssetResolutionOutsideNoteFolder(t *testing.T) {
	tmp := t.TempDir()
	vault := filepath.Join(tmp, "vault")
	writeTmp(t, vault, "attachments/diagram.png", "png-bytes")
	writeTmp(t, vault, "attachments/report.pdf", "pdf-bytes")
	writeTmp(t, vault, "a/dup.png", "png-bytes")
	writeTmp(t, vault, "b/dup.png", "png-bytes")
	writeTmp(t, vault, "LICENSE", "license-text")
	writeTmp(t, tmp, "outside.png", "png-bytes")

	plan := &PlanResult{Items: []PlanItem{
		{SourcePath: "Notes/SubNote.md", TargetPath: "notes/subnote", Kind: tree.NodeKindPage},
		{SourcePath: "Notes/v1.0.md", TargetPath: "notes/v1-0", Kind: tree.NodeKindPage},
	}}
	page := &tree.Page{PageNode: &tree.PageNode{ID: "p1", Kind: tree.NodeKindPage}}

	tests := []struct {
		name        string
		content     string
		want        string
		wantUploads []string
		wantNotes   []string
	}{
		{
			name:        "wiki embed with vault-root path",
			content:     "![[attachments/diagram.png]]",
			want:        "![diagram.png](/assets/p1/diagram.png)",
			wantUploads: []string{"diagram.png"},
		},
		{
			name:        "wiki embed with unique basename",
			content:     "![[diagram.png]]",
			want:        "![diagram.png](/assets/p1/diagram.png)",
			wantUploads: []string{"diagram.png"},
		},
		{
			name:        "wiki embed basename matches case-insensitively",
			content:     "![[Diagram.PNG]]",
			want:        "![Diagram.PNG](/assets/p1/diagram.png)",
			wantUploads: []string{"diagram.png"},
		},
		{
			name:        "markdown image with vault-root path",
			content:     "![d](attachments/diagram.png)",
			want:        "![d](/assets/p1/diagram.png)",
			wantUploads: []string{"diagram.png"},
		},
		{
			name:        "markdown image with unique basename",
			content:     "![d](diagram.png)",
			want:        "![d](/assets/p1/diagram.png)",
			wantUploads: []string{"diagram.png"},
		},
		{
			name:        "pdf wiki embed with vault-root path",
			content:     "![[attachments/report.pdf]]",
			want:        "![report.pdf](/assets/p1/report.pdf)",
			wantUploads: []string{"report.pdf"},
		},
		{
			name:        "pdf wiki embed with unique basename",
			content:     "![[report.pdf]]",
			want:        "![report.pdf](/assets/p1/report.pdf)",
			wantUploads: []string{"report.pdf"},
		},
		{
			name:        "pdf wiki link with unique basename stays normal link",
			content:     "[[report.pdf]]",
			want:        "[report.pdf](/assets/p1/report.pdf)",
			wantUploads: []string{"report.pdf"},
		},
		{
			name:    "explicitly relative miss does not fall back to vault root or basename",
			content: "![d](./diagram.png)",
			want:    "![d](./diagram.png)",
		},
		{
			name:    "ambiguous basename is not guessed",
			content: "![d](dup.png)",
			want:    "![d](dup.png)",
		},
		{
			name:      "unresolved wiki asset embed with path stays verbatim and records note",
			content:   "![[attachments/missing.png]]",
			want:      "![[attachments/missing.png]]",
			wantNotes: []string{"Unresolved asset embed: attachments/missing.png"},
		},
		{
			name:      "unresolved wiki asset embed with alias stays verbatim and records note",
			content:   "![[attachments/missing.png|300]]",
			want:      "![[attachments/missing.png|300]]",
			wantNotes: []string{"Unresolved asset embed: attachments/missing.png"},
		},
		{
			name:      "unresolved wiki pdf embed with anchor stays verbatim and records note",
			content:   "![[attachments/missing.pdf#page=2]]",
			want:      "![[attachments/missing.pdf#page=2]]",
			wantNotes: []string{"Unresolved asset embed: attachments/missing.pdf"},
		},
		{
			name:      "ambiguous basename wiki embed stays verbatim and records note",
			content:   "![[dup.png]]",
			want:      "![[dup.png]]",
			wantNotes: []string{"Unresolved asset embed: dup.png"},
		},
		{
			name:      "explicitly relative miss wiki embed stays verbatim and records note",
			content:   "![[./diagram.png]]",
			want:      "![[./diagram.png]]",
			wantNotes: []string{"Unresolved asset embed: ./diagram.png"},
		},
		{
			name:      "duplicate unresolved wiki embed records note once",
			content:   "![[missing.png]]\n![[missing.png]]",
			want:      "![[missing.png]]\n![[missing.png]]",
			wantNotes: []string{"Unresolved asset embed: missing.png"},
		},
		{
			name:    "unresolved wiki embed inside code is untouched without note",
			content: "`![[missing.png]]`\n\n```md\n![[attachments/missing.png]]\n```",
			want:    "`![[missing.png]]`\n\n```md\n![[attachments/missing.png]]\n```",
		},
		{
			name:    "planned page embed with dot in name still converts to page link",
			content: "![[v1.0]]",
			want:    "[[v1.0]]",
		},
		{
			name:    "external url wiki embed stays verbatim without note",
			content: "![[https://example.com/pic.png]]",
			want:    "![[https://example.com/pic.png]]",
		},
		{
			name:    "wiki link without file extension stays a page link",
			content: "[[LICENSE]]",
			want:    "[[LICENSE]]",
		},
		{
			name:    "file outside the import workspace is not resolved by path",
			content: "![d](../../outside.png)",
			want:    "![d](../../outside.png)",
		},
		{
			name:    "file outside the import workspace is not resolved through a cleaned vault-root path",
			content: "![d](attachments/../../../outside.png)",
			want:    "![d](attachments/../../../outside.png)",
		},
		{
			name:    "file outside the import workspace is not resolved through backslash traversal",
			content: `![d](..\..\outside.png)`,
			want:    `![d](..\..\outside.png)`,
		},
		{
			name:    "drive-letter path is not resolved",
			content: `![d](C:\outside.png)`,
			want:    `![d](C:\outside.png)`,
		},
		{
			name:    "file outside the import workspace is not resolved by basename",
			content: "![d](outside.png)",
			want:    "![d](outside.png)",
		},
		{
			name:      "wiki embed outside the import workspace stays verbatim and records note",
			content:   "![[../../outside.png]]",
			want:      "![[../../outside.png]]",
			wantNotes: []string{"Unresolved asset embed: ../../outside.png"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transformer := newContentTransformer(plan, vault, 1234, newTestSlugService())
			wiki := &fakeExecWiki{}
			got, notes, err := transformer.TransformContent("editor", "Notes/SubNote.md", page, tt.content, wiki)
			if err != nil {
				t.Fatalf("TransformContent err: %v", err)
			}
			if got != tt.want {
				t.Fatalf("TransformContent = %q, want %q", got, tt.want)
			}
			if !slices.Equal(wiki.uploadedAssets, tt.wantUploads) {
				t.Fatalf("uploaded assets = %v, want %v", wiki.uploadedAssets, tt.wantUploads)
			}
			if !slices.Equal(notes, tt.wantNotes) {
				t.Fatalf("notes = %v, want %v", notes, tt.wantNotes)
			}
		})
	}

	t.Run("empty source base path does not error on bare asset", func(t *testing.T) {
		transformer := newContentTransformer(plan, "", 1234, newTestSlugService())
		wiki := &fakeExecWiki{}
		got, notes, err := transformer.TransformContent("editor", "Notes/SubNote.md", page, "![[diagram.png]]", wiki)
		if err != nil {
			t.Fatalf("TransformContent err: %v", err)
		}
		if got != "![[diagram.png]]" {
			t.Fatalf("TransformContent = %q, want %q", got, "![[diagram.png]]")
		}
		if len(wiki.uploadedAssets) != 0 {
			t.Fatalf("uploaded assets = %v, want none", wiki.uploadedAssets)
		}
		if !slices.Equal(notes, []string{"Unresolved asset embed: diagram.png"}) {
			t.Fatalf("notes = %v, want unresolved embed note", notes)
		}
	})
}

// Links to imported pages must point where the planner puts them: a route name
// (settings) gets a suffix only as the first segment, so "settings/x.md" and
// "docs/settings.md" resolve to "/settings-1/x" and "/docs/settings".
func TestContentTransformer_RootReservedSlugs_LinksMatchPlannedPaths(t *testing.T) {
	tmp := t.TempDir()
	sources := []string{"Settings/X.md", "Docs/Settings.md", "Guide/Settings/Y.md", "current.md"}
	files := make([]ImportMDFile, 0, len(sources))
	for _, source := range sources {
		writeTmp(t, tmp, source, "# Page")
		files = append(files, ImportMDFile{SourcePath: source})
	}
	plan, err := newPlannerWithFake(&fakeWiki{treeHash: "h", lookups: map[string]*tree.PathLookup{}}).
		CreatePlan(files, PlanOptions{SourceBasePath: tmp})
	if err != nil {
		t.Fatalf("CreatePlan err: %v", err)
	}
	if len(plan.Errors) != 0 {
		t.Fatalf("plan errors = %#v", plan.Errors)
	}

	transformer := newContentTransformer(plan, tmp, 1234, newTestSlugService())
	page := &tree.Page{PageNode: &tree.PageNode{ID: "p1", Kind: tree.NodeKindPage}}

	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "link into a top-level route-name folder", content: "[x](Settings/X.md)", want: "[x](/settings-1/x)"},
		{name: "link to a nested route-name page", content: "[s](Docs/Settings.md)", want: "[s](/docs/settings)"},
		{name: "link resolved by a unique path suffix", content: "[y](Settings/Y.md)", want: "[y](/guide/settings/y)"},
		{name: "wiki link path hint to a planned page", content: "[[Settings/X]]", want: "[[settings-1/x]]"},
		{name: "unresolved wiki link path hint at the top level", content: "[[Settings/Missing]]", want: "[[settings-1/missing]]"},
		{name: "unresolved nested wiki link path hint", content: "[[Docs/Settings/Missing]]", want: "[[docs/settings/missing]]"},
		{name: "unresolved wiki link anchor at the top level", content: "[[Settings/Missing#H|M]]", want: "[M](/settings-1/missing#H)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := transformer.TransformContent("editor", "current.md", page, tc.content, &fakeExecWiki{})
			if err != nil {
				t.Fatalf("TransformContent err: %v", err)
			}
			if got != tc.want {
				t.Fatalf("TransformContent(%q) = %q, want %q", tc.content, got, tc.want)
			}
		})
	}
}
