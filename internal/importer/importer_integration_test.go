package importer_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/markdown"
	"github.com/perber/wiki/internal/core/tree"
	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/importer"
	"github.com/perber/wiki/internal/properties"
	"github.com/perber/wiki/internal/tags"
	"github.com/perber/wiki/internal/test_utils"
	"github.com/perber/wiki/internal/wiki"
)

func integMustWrite(t *testing.T, base, rel, content string) string {
	t.Helper()
	abs := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	return abs
}

func integFixturePath(t *testing.T, rel string) string {
	t.Helper()
	return test_utils.FixturePath(t, rel, "fixtures", "internal/importer/fixtures")
}

func integCopyFixtureToTemp(t *testing.T, rel string) string {
	t.Helper()
	sourceRoot := integFixturePath(t, rel)
	destRoot := filepath.Join(t.TempDir(), rel)

	err := filepath.Walk(sourceRoot, func(sourcePath string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relativePath, err := filepath.Rel(sourceRoot, sourcePath)
		if err != nil {
			return err
		}
		if relativePath == "." {
			return os.MkdirAll(destRoot, 0o755)
		}
		destPath := filepath.Join(destRoot, relativePath)
		if info.IsDir() {
			return os.MkdirAll(destPath, 0o755)
		}
		raw, err := os.ReadFile(sourcePath)
		if err != nil {
			return err
		}
		return os.WriteFile(destPath, raw, 0o644)
	})
	if err != nil {
		t.Fatalf("copy fixture %q: %v", rel, err)
	}
	return destRoot
}

func newTestWiki(t *testing.T) *wiki.Wiki {
	t.Helper()
	return newTestWikiIn(t, t.TempDir())
}

// newTestWikiIn opens a wiki on storageDir, which may already hold pages.
func newTestWikiIn(t *testing.T, storageDir string) *wiki.Wiki {
	t.Helper()
	w, err := wiki.NewWiki(&wiki.WikiOptions{
		StorageDir:          storageDir,
		AdminPassword:       "adminpassword",
		JWTSecret:           "secretkey",
		AccessTokenTimeout:  15 * time.Minute,
		RefreshTokenTimeout: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("NewWiki err: %v", err)
	}
	return w
}

func newTestImporterService(t *testing.T, w *wiki.Wiki) *importer.ImporterService {
	t.Helper()
	planner := importer.NewPlanner(wiki.NewWikiImportAdapter(w), tree.NewSlugService(httpinternal.ReservedTopLevelSegments()), "")
	importerDir := filepath.Join(w.GetStorageDir(), ".importer")
	return importer.NewImporterService(
		planner,
		importer.NewPlanStore(filepath.Join(importerDir, "current-plan.json")),
		filepath.Join(importerDir, "workspaces"),
		0,
	)
}

func newImporterProbe(w *wiki.Wiki) *wiki.WikiImportAdapter {
	return wiki.NewWikiImportAdapter(w)
}

func TestImporterService_ExecuteCurrentPlan_WritesPreservedFrontmatterToDisk(t *testing.T) {
	ws := t.TempDir()
	integMustWrite(t, ws, "Imported.md", "---\naliases:\n  - alpha\ncustom_key: keep-me\nleafwiki_id: source-id\ntitle: Imported Title\n---\n\n# Imported Title\nBody")

	w := newTestWiki(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	is := newTestImporterService(t, w)

	plan, err := is.CreateImportPlanFromFolder(ws, "")
	if err != nil {
		t.Fatalf("createImportPlanFromFolder err: %v", err)
	}
	if len(plan.Items) != 1 {
		t.Fatalf("expected one plan item, got %#v", plan.Items)
	}

	res, err := is.ExecuteCurrentPlan("system")
	if err != nil {
		t.Fatalf("ExecuteCurrentPlan err: %v", err)
	}
	if res.ImportedCount != 1 || res.SkippedCount != 0 {
		t.Fatalf("unexpected result: imported=%d skipped=%d", res.ImportedCount, res.SkippedCount)
	}

	rawBytes, err := os.ReadFile(filepath.Join(w.GetStorageDir(), "root", "imported.md"))
	if err != nil {
		t.Fatalf("ReadFile err: %v", err)
	}
	raw := string(rawBytes)

	fm, body, has, err := markdown.ParseFrontmatter(raw)
	if err != nil {
		t.Fatalf("ParseFrontmatter err: %v", err)
	}
	if !has {
		t.Fatalf("expected frontmatter in written file, got: %q", raw)
	}
	if body != "\n# Imported Title\nBody" {
		t.Fatalf("unexpected body: %q", body)
	}
	if got := fm.ExtraFields["custom_key"]; got != "keep-me" {
		t.Fatalf("expected custom_key to be preserved, got %#v", got)
	}
	if got := fm.ExtraFields["title"]; got != "Imported Title" {
		t.Fatalf("expected title to be preserved, got %#v", got)
	}
	aliases, ok := fm.ExtraFields["aliases"].([]interface{})
	if !ok || len(aliases) != 1 || aliases[0] != "alpha" {
		t.Fatalf("expected aliases to be preserved, got %#v", fm.ExtraFields["aliases"])
	}
	if strings.Contains(raw, "leafwiki_id: source-id") {
		t.Fatalf("expected source leafwiki_id to be dropped, got: %q", raw)
	}
	if fm.LeafWikiID == "" {
		t.Fatalf("expected written file to contain generated leafwiki_id")
	}
	if fm.LeafWikiTitle != "Imported Title" {
		t.Fatalf("expected written file to contain effective leafwiki_title, got %q", fm.LeafWikiTitle)
	}
}

func TestImporterService_ExecuteCurrentPlan_IndexesTagsAndPropertiesImmediately(t *testing.T) {
	ws := t.TempDir()
	integMustWrite(t, ws, "Imported.md", "---\ntags:\n  - React\n  - docs\nstatus: published\nowner: alice\npriority: 3\nowners:\n  - alice\n---\n\n# Imported Title\nBody")

	w := newTestWiki(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	is := newTestImporterService(t, w)

	if _, err := is.CreateImportPlanFromFolder(ws, ""); err != nil {
		t.Fatalf("createImportPlanFromFolder err: %v", err)
	}

	if _, err := is.ExecuteCurrentPlan("system"); err != nil {
		t.Fatalf("ExecuteCurrentPlan err: %v", err)
	}

	tagsStore, err := tags.NewTagsStore(w.GetStorageDir())
	if err != nil {
		t.Fatalf("NewTagsStore err: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(tagsStore.Close, t)

	allTags, err := tagsStore.GetAllTags("", 20)
	if err != nil {
		t.Fatalf("GetAllTags err: %v", err)
	}
	if len(allTags) != 2 {
		t.Fatalf("expected 2 indexed tags, got %#v", allTags)
	}

	reactPageIDs, err := tagsStore.GetPageIDsByTags([]string{"react"})
	if err != nil {
		t.Fatalf("GetPageIDsByTags err: %v", err)
	}
	if len(reactPageIDs) != 1 {
		t.Fatalf("expected react tag to be indexed for one page, got %v", reactPageIDs)
	}

	propsStore, err := properties.NewPropertiesStore(w.GetStorageDir())
	if err != nil {
		t.Fatalf("NewPropertiesStore err: %v", err)
	}
	defer test_utils.WrapCloseWithErrorCheck(propsStore.Close, t)

	keys, err := propsStore.GetAllPropertyKeys("", 20)
	if err != nil {
		t.Fatalf("GetAllPropertyKeys err: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("expected 2 indexed string properties, got %#v", keys)
	}

	statusPageIDs, err := propsStore.GetPageIDsByProperty("status", "published")
	if err != nil {
		t.Fatalf("GetPageIDsByProperty(status) err: %v", err)
	}
	if len(statusPageIDs) != 1 {
		t.Fatalf("expected status property to be indexed for one page, got %v", statusPageIDs)
	}

	ownerPageIDs, err := propsStore.GetPageIDsByProperty("owner", "alice")
	if err != nil {
		t.Fatalf("GetPageIDsByProperty(owner) err: %v", err)
	}
	if len(ownerPageIDs) != 1 {
		t.Fatalf("expected owner property to be indexed for one page, got %v", ownerPageIDs)
	}

	priorityPageIDs, err := propsStore.GetPageIDsByProperty("priority", "3")
	if err != nil {
		t.Fatalf("GetPageIDsByProperty(priority) err: %v", err)
	}
	if len(priorityPageIDs) != 0 {
		t.Fatalf("expected numeric property to be skipped, got %v", priorityPageIDs)
	}
}

func TestImporterService_ExecuteCurrentPlan_RewritesLinksAndUploadsAssetsToDisk(t *testing.T) {
	ws := t.TempDir()
	integMustWrite(t, ws, "Guides/index.md", "# Guides")
	integMustWrite(t, ws, "Guides/Setup.md", strings.Join([]string{
		"# Setup",
		"",
		"[Guide Home](/Guides/)",
		"[API](../Reference/Endpoints.md#intro)",
		"![[./images/logo.png]]",
		"[Manual](/shared/manual.pdf)",
		"[[Reference/Endpoints|API Alias]]",
	}, "\n"))
	integMustWrite(t, ws, "Reference/Endpoints.md", "# Endpoints")
	integMustWrite(t, ws, "Guides/images/logo.png", "png-bytes")
	integMustWrite(t, ws, "shared/manual.pdf", "pdf-bytes")

	w := newTestWiki(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	is := newTestImporterService(t, w)
	probe := newImporterProbe(w)

	plan, err := is.CreateImportPlanFromFolder(ws, "")
	if err != nil {
		t.Fatalf("createImportPlanFromFolder err: %v", err)
	}
	if len(plan.Items) != 3 {
		t.Fatalf("expected three plan items, got %#v", plan.Items)
	}

	if _, err := is.ExecuteCurrentPlan("system"); err != nil {
		t.Fatalf("ExecuteCurrentPlan err: %v", err)
	}

	setupPage, err := probe.FindByPath("guides/setup")
	if err != nil {
		t.Fatalf("FindByPath err: %v", err)
	}

	for _, expected := range []string{
		"[Guide Home](/guides)",
		"[API](/reference/endpoints#intro)",
		"[[reference/endpoints|API Alias]]",
		"/assets/" + setupPage.ID + "/logo.png",
		"/assets/" + setupPage.ID + "/manual.pdf",
	} {
		if !strings.Contains(setupPage.Content, expected) {
			t.Fatalf("expected content to contain %q, got:\n%s", expected, setupPage.Content)
		}
	}

	assets, err := probe.ListAssets(setupPage.ID)
	if err != nil {
		t.Fatalf("ListAssets err: %v", err)
	}
	if len(assets) != 2 {
		t.Fatalf("expected 2 uploaded assets, got %#v", assets)
	}
}

func TestImporterService_ExecuteCurrentPlan_ImportsFixturePackage(t *testing.T) {
	ws := integCopyFixtureToTemp(t, "link-assets-package")

	w := newTestWiki(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	is := newTestImporterService(t, w)
	probe := newImporterProbe(w)

	plan, err := is.CreateImportPlanFromFolder(ws, "")
	if err != nil {
		t.Fatalf("createImportPlanFromFolder err: %v", err)
	}
	if len(plan.Items) != 5 {
		t.Fatalf("expected five plan items, got %#v", plan.Items)
	}

	if _, err := is.ExecuteCurrentPlan("system"); err != nil {
		t.Fatalf("ExecuteCurrentPlan err: %v", err)
	}

	setupPage, err := probe.FindByPath("guides/setup")
	if err != nil {
		t.Fatalf("FindByPath guides/setup err: %v", err)
	}

	for _, expected := range []string{
		"[Relative MD](/reference/endpoints)",
		"[Absolute MD](/reference/endpoints)",
		"[Container](/guides)",
		"[[reference/endpoints]]",
		"[[reference/endpoints|API Alias]]",
		"![Relative Image](/assets/" + setupPage.ID + "/logo.png)",
		"[Manual](/assets/" + setupPage.ID + "/manual.pdf)",
		"![logo.png](/assets/" + setupPage.ID + "/logo.png)",
		"`[Inline](../Reference/Endpoints.md)`",
		"`[[Reference/Endpoints|Inline Alias]]`",
		"[Fenced](../Reference/Endpoints.md)",
		"[[Reference/Endpoints|Fence Alias]]",
		"![[./images/logo.png]]",
	} {
		if !strings.Contains(setupPage.Content, expected) {
			t.Fatalf("expected setup content to contain %q, got:\n%s", expected, setupPage.Content)
		}
	}

	assets, err := probe.ListAssets(setupPage.ID)
	if err != nil {
		t.Fatalf("ListAssets err: %v", err)
	}
	if len(assets) != 2 {
		t.Fatalf("expected 2 uploaded assets, got %#v", assets)
	}

	if _, err := probe.FindByPath("reference/endpoints"); err != nil {
		t.Fatalf("FindByPath reference/endpoints err: %v", err)
	}
	if _, err := probe.FindByPath("reference/api"); err != nil {
		t.Fatalf("FindByPath reference/api err: %v", err)
	}
	if _, err := probe.FindByPath("guides"); err != nil {
		t.Fatalf("FindByPath guides err: %v", err)
	}
	if _, err := probe.FindByPath("readme"); err != nil {
		t.Fatalf("FindByPath readme err: %v", err)
	}
}

func TestImporterService_ExecuteCurrentPlan_ImportsLeafWikiNestedFixture(t *testing.T) {
	ws := integCopyFixtureToTemp(t, "leafwiki-nested-package")

	w := newTestWiki(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	is := newTestImporterService(t, w)
	probe := newImporterProbe(w)

	plan, err := is.CreateImportPlanFromFolder(ws, "")
	if err != nil {
		t.Fatalf("createImportPlanFromFolder err: %v", err)
	}
	if len(plan.Items) != 5 {
		t.Fatalf("expected five plan items, got %#v", plan.Items)
	}

	if _, err := is.ExecuteCurrentPlan("system"); err != nil {
		t.Fatalf("ExecuteCurrentPlan err: %v", err)
	}

	introPage, err := probe.FindByPath("intro")
	if err != nil {
		t.Fatalf("FindByPath intro err: %v", err)
	}
	gettingStartedPage, err := probe.FindByPath("docs/getting-started")
	if err != nil {
		t.Fatalf("FindByPath docs/getting-started err: %v", err)
	}
	basicGuidePage, err := probe.FindByPath("docs/guides/basic-guide")
	if err != nil {
		t.Fatalf("FindByPath docs/guides/basic-guide err: %v", err)
	}
	if _, err := probe.FindByPath("docs"); err != nil {
		t.Fatalf("FindByPath docs err: %v", err)
	}
	if _, err := probe.FindByPath("docs/guides"); err != nil {
		t.Fatalf("FindByPath docs/guides err: %v", err)
	}

	for _, expected := range []string{
		"[Getting Started](/docs/getting-started)",
		"[[docs/guides/basic-guide|Basic Guide]]",
	} {
		if !strings.Contains(introPage.Content, expected) {
			t.Fatalf("expected intro content to contain %q, got:\n%s", expected, introPage.Content)
		}
	}

	for _, expected := range []string{
		"[Intro](/intro)",
		"[Basic Guide](/docs/guides/basic-guide)",
	} {
		if !strings.Contains(gettingStartedPage.Content, expected) {
			t.Fatalf("expected getting-started content to contain %q, got:\n%s", expected, gettingStartedPage.Content)
		}
	}

	for _, expected := range []string{
		"[Introduction](/intro)",
		"[Documentation](/docs)",
	} {
		if !strings.Contains(basicGuidePage.Content, expected) {
			t.Fatalf("expected basic-guide content to contain %q, got:\n%s", expected, basicGuidePage.Content)
		}
	}

	rawIntroBytes, err := os.ReadFile(filepath.Join(w.GetStorageDir(), "root", "intro.md"))
	if err != nil {
		t.Fatalf("ReadFile intro err: %v", err)
	}
	rawIntro := string(rawIntroBytes)

	fm, body, has, err := markdown.ParseFrontmatter(rawIntro)
	if err != nil {
		t.Fatalf("ParseFrontmatter intro err: %v", err)
	}
	if !has {
		t.Fatalf("expected intro frontmatter, got %q", rawIntro)
	}
	if strings.Contains(rawIntro, "leafwiki_id: intro-source") {
		t.Fatalf("expected source leafwiki_id to be replaced, got: %q", rawIntro)
	}
	if fm.LeafWikiID == "" {
		t.Fatalf("expected regenerated leafwiki_id")
	}
	if fm.LeafWikiTitle != "Introduction" {
		t.Fatalf("expected leafwiki_title Introduction, got %q", fm.LeafWikiTitle)
	}
	if fm.LeafWikiCreatorID != "system" {
		t.Fatalf("expected creator to reflect imported page ownership, got %q", fm.LeafWikiCreatorID)
	}
	if fm.LeafWikiLastAuthorID != "system" {
		t.Fatalf("expected last author to reflect import execution user, got %q", fm.LeafWikiLastAuthorID)
	}
	if fm.LeafWikiCreatedAt == "" {
		t.Fatalf("expected created_at to be written")
	}
	if fm.LeafWikiUpdatedAt == "" {
		t.Fatalf("expected updated_at to be written")
	}
	if got := fm.ExtraFields["category"]; got != "onboarding" {
		t.Fatalf("expected category extra field preserved, got %#v", got)
	}
	aliases, ok := fm.ExtraFields["aliases"].([]interface{})
	if !ok || len(aliases) != 1 || aliases[0] != "start" {
		t.Fatalf("expected aliases to be preserved, got %#v", fm.ExtraFields["aliases"])
	}
	if !strings.Contains(body, "[Getting Started](/docs/getting-started)") {
		t.Fatalf("expected rewritten body in persisted intro file, got:\n%s", body)
	}
}

func TestImporterService_ExecuteCurrentPlan_ImportsObsidianWikiLinksFixture(t *testing.T) {
	ws := integCopyFixtureToTemp(t, "obsidian-wikilinks-package")

	w := newTestWiki(t)
	defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
	is := newTestImporterService(t, w)
	probe := newImporterProbe(w)

	plan, err := is.CreateImportPlanFromFolder(ws, "")
	if err != nil {
		t.Fatalf("createImportPlanFromFolder err: %v", err)
	}
	if len(plan.Items) != 5 {
		t.Fatalf("expected five plan items, got %#v", plan.Items)
	}

	if _, err := is.ExecuteCurrentPlan("system"); err != nil {
		t.Fatalf("ExecuteCurrentPlan err: %v", err)
	}

	homePage, err := probe.FindByPath("home")
	if err != nil {
		t.Fatalf("FindByPath home err: %v", err)
	}
	projectPlanPage, err := probe.FindByPath("project-plan")
	if err != nil {
		t.Fatalf("FindByPath project-plan err: %v", err)
	}
	brainstormPage, err := probe.FindByPath("daily/brainstorm")
	if err != nil {
		t.Fatalf("FindByPath daily/brainstorm err: %v", err)
	}
	meetingNotesPage, err := probe.FindByPath("daily/meeting-notes")
	if err != nil {
		t.Fatalf("FindByPath daily/meeting-notes err: %v", err)
	}
	if _, err := probe.FindByPath("archive/meeting-notes"); err != nil {
		t.Fatalf("FindByPath archive/meeting-notes err: %v", err)
	}

	for _, expected := range []string{
		"[[Project Plan]]",
		"[[Brainstorm]]",
		"[[Meeting Notes]]",
		"[[daily/meeting-notes|Meeting Alias]]",
		"![diagram.png](/assets/" + homePage.ID + "/diagram.png)",
		"`[[Project Plan]]`",
		"[[Daily/Meeting Notes]]",
		"![[Attachments/diagram.png]]",
	} {
		if !strings.Contains(homePage.Content, expected) {
			t.Fatalf("expected home content to contain %q, got:\n%s", expected, homePage.Content)
		}
	}

	for _, expected := range []string{
		"[[daily/meeting-notes]]",
		"[Home](/home)",
	} {
		if !strings.Contains(projectPlanPage.Content, expected) {
			t.Fatalf("expected project-plan content to contain %q, got:\n%s", expected, projectPlanPage.Content)
		}
	}

	if !strings.Contains(meetingNotesPage.Content, "[[Home]]") {
		t.Fatalf("expected meeting-notes content to contain home wikilink, got:\n%s", meetingNotesPage.Content)
	}
	if !strings.Contains(brainstormPage.Content, "[[Home]]") {
		t.Fatalf("expected brainstorm content to contain home wikilink, got:\n%s", brainstormPage.Content)
	}

	assets, err := probe.ListAssets(homePage.ID)
	if err != nil {
		t.Fatalf("ListAssets err: %v", err)
	}
	if len(assets) != 1 {
		t.Fatalf("expected 1 uploaded asset, got %#v", assets)
	}
}

// Route names (settings, history, ...) are reserved only directly under the
// root. The planner suffixes them where an imported page lands at the top
// level, and every link to that page, relative or wiki link with a path hint,
// must be rewritten to the same planned path, with and without a target base.
func TestImporterService_ExecuteCurrentPlan_RootReservedSlugsKeepLinksConsistent(t *testing.T) {
	tests := []struct {
		name       string
		targetBase string
		settings   string
		history    string
	}{
		{name: "import at the root", targetBase: "", settings: "settings-1", history: "history-1"},
		{name: "import below a target base", targetBase: "wiki", settings: "wiki/settings", history: "wiki/history"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ws := t.TempDir()
			integMustWrite(t, ws, "Settings.md", "# Settings")
			integMustWrite(t, ws, "History/index.md", "# History")
			integMustWrite(t, ws, "History/X.md", "# X\n\n[back](../Settings.md)")
			integMustWrite(t, ws, "Docs/Settings.md", "# Docs Settings\n\n[x](../History/X.md)\n[[History/X]]\n[[History/X#Top|Top]]")
			integMustWrite(t, ws, "Home.md", "# Home\n\n[s](Settings.md)\n[x](History/X.md)\n[d](Docs/Settings.md)\n[[History/X]]\n[[Docs/Settings|DS]]")

			w := newTestWiki(t)
			defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
			is := newTestImporterService(t, w)
			probe := newImporterProbe(w)

			plan, err := is.CreateImportPlanFromFolder(ws, tc.targetBase)
			if err != nil {
				t.Fatalf("CreateImportPlanFromFolder err: %v", err)
			}
			if len(plan.Errors) != 0 {
				t.Fatalf("plan errors = %#v", plan.Errors)
			}
			res, err := is.ExecuteCurrentPlan("system")
			if err != nil {
				t.Fatalf("ExecuteCurrentPlan err: %v", err)
			}
			if res.ImportedCount != 5 {
				t.Fatalf("imported %d pages, want 5: %#v", res.ImportedCount, res)
			}

			prefix := ""
			if tc.targetBase != "" {
				prefix = tc.targetBase + "/"
			}
			wantContent := map[string][]string{
				tc.settings:              nil,
				tc.history:               nil,
				tc.history + "/x":        {"[back](/" + tc.settings + ")"},
				prefix + "docs/settings": {"[x](/" + tc.history + "/x)", "[[" + tc.history + "/x]]", "[Top](/" + tc.history + "/x#Top)"},
				prefix + "home": {
					"[s](/" + tc.settings + ")",
					"[x](/" + tc.history + "/x)",
					"[d](/" + prefix + "docs/settings)",
					"[[" + tc.history + "/x]]",
					"[[" + prefix + "docs/settings|DS]]",
				},
			}
			for route, fragments := range wantContent {
				page, err := probe.FindByPath(route)
				if err != nil {
					t.Fatalf("FindByPath(%q) err: %v", route, err)
				}
				for _, fragment := range fragments {
					if !strings.Contains(page.Content, fragment) {
						t.Fatalf("%s content does not contain %q:\n%s", route, fragment, page.Content)
					}
				}
			}
		})
	}
}

// The planner rejects a target base path the executor could not create, with
// the real tree and route names, and accepts one below a top-level section
// that predates the reservation, which the executor imports into.
func TestImporterService_CreateImportPlanFromFolder_TargetBaseBelowRootReservedName(t *testing.T) {
	tests := []struct {
		name        string
		targetBase  string
		wantSegment string // "" means the import succeeds
		wantRoute   string
	}{
		{name: "new route name section", targetBase: "history/imported", wantSegment: "history"},
		{name: "existing legacy section", targetBase: "settings/imported", wantRoute: "settings/imported/page"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storage := t.TempDir()
			integMustWrite(t, storage, "root/settings/index.md", "# Settings")
			ws := t.TempDir()
			integMustWrite(t, ws, "Page.md", "# Page")

			w := newTestWikiIn(t, storage)
			defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
			is := newTestImporterService(t, w)

			plan, err := is.CreateImportPlanFromFolder(ws, tc.targetBase)
			if tc.wantSegment != "" {
				var baseErr *importer.TargetBasePathError
				if !errors.As(err, &baseErr) || baseErr.Segment != tc.wantSegment {
					t.Fatalf("CreateImportPlanFromFolder = %v, %v; want a TargetBasePathError on %q", plan, err, tc.wantSegment)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateImportPlanFromFolder err: %v", err)
			}
			res, err := is.ExecuteCurrentPlan("system")
			if err != nil {
				t.Fatalf("ExecuteCurrentPlan err: %v", err)
			}
			if res.ImportedCount != 1 {
				t.Fatalf("imported %d pages, want 1: %#v", res.ImportedCount, res)
			}
			if _, err := newImporterProbe(w).FindByPath(tc.wantRoute); err != nil {
				t.Fatalf("FindByPath(%q) err: %v", tc.wantRoute, err)
			}
		})
	}
}

// Planner and executor agree on the target base path: a base the planner
// accepts imports its item; a base the planner lets through must not plan
// items that every execution then fails. Covers how the base is spelled
// (slashes, dot segments, backslashes, case, length, Unicode).
func TestImporterService_TargetBasePath_PlannerAndExecutorAgree(t *testing.T) {
	tests := []struct {
		name        string
		targetBase  string
		wantSegment string // planner rejects with this segment; "" means it imports
		wantRoute   string
	}{
		{name: "dot prefix", targetBase: "./history", wantSegment: "history"},
		{name: "trailing slash", targetBase: "history/", wantSegment: "history"},
		{name: "double leading slash", targetBase: "//history", wantSegment: "history"},
		{name: "legacy section spelled with slashes", targetBase: "//settings/", wantRoute: "settings/page"},
		{name: "double inner slash", targetBase: "docs//new", wantRoute: "docs/new/page"},
		{name: "dot segment inside", targetBase: "docs/./new", wantRoute: "docs/new/page"},
		{name: "climbs out of a route name", targetBase: "settings/../docs", wantRoute: "docs/page"},
		{name: "surrounding spaces", targetBase: "  docs  ", wantRoute: "docs/page"},
		{name: "only a dot", targetBase: ".", wantRoute: "page"},
		// A leading ".." cannot climb above the root; it cleans away like "." does.
		{name: "leading parent segment", targetBase: "../x", wantRoute: "x/page"},
		{name: "climbs above the root", targetBase: "a/../..", wantRoute: "page"},
		{name: "backslash separated", targetBase: `docs\new`, wantSegment: `docs\new`},
		{name: "windows drive path", targetBase: `C:\docs`, wantSegment: `C:\docs`},
		{name: "unicode segment", targetBase: "café", wantSegment: "café"},
		// A segment past the file system name limit (255 bytes) passes IsValidSlug
		// and fails on execution; slugs have no length rule yet, so not covered here.
		{name: "long segment", targetBase: strings.Repeat("a", 120), wantRoute: strings.Repeat("a", 120) + "/page"},
		{name: "legacy section in another case", targetBase: "Settings/x", wantRoute: "settings/x/page"},
		{name: "below legacy section", targetBase: "settings/x", wantRoute: "settings/x/page"},
		{name: "structural name below legacy section", targetBase: "settings/assets", wantSegment: "assets"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			storage := t.TempDir()
			integMustWrite(t, storage, "root/settings/index.md", "# Settings")
			integMustWrite(t, storage, "root/docs/index.md", "# Docs")
			ws := t.TempDir()
			integMustWrite(t, ws, "Page.md", "# Page")

			w := newTestWikiIn(t, storage)
			defer test_utils.WrapCloseWithErrorCheck(w.Close, t)
			is := newTestImporterService(t, w)

			plan, err := is.CreateImportPlanFromFolder(ws, tc.targetBase)
			if tc.wantSegment != "" {
				var baseErr *importer.TargetBasePathError
				if !errors.As(err, &baseErr) || baseErr.Segment != tc.wantSegment {
					t.Fatalf("CreateImportPlanFromFolder = %+v, %v; want a TargetBasePathError on %q", plan, err, tc.wantSegment)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateImportPlanFromFolder err: %v", err)
			}
			if len(plan.Items) != 1 || len(plan.Errors) != 0 {
				t.Fatalf("plan items = %+v, errors = %q; want one item", plan.Items, plan.Errors)
			}
			res, err := is.ExecuteCurrentPlan("system")
			if err != nil {
				t.Fatalf("ExecuteCurrentPlan err: %v", err)
			}
			if res.ImportedCount != 1 {
				var itemErrs []string
				for _, item := range res.Items {
					if item.Error != nil {
						itemErrs = append(itemErrs, *item.Error)
					}
				}
				t.Fatalf("imported %d pages, want 1; item errors: %q", res.ImportedCount, itemErrs)
			}
			if _, err := newImporterProbe(w).FindByPath(tc.wantRoute); err != nil {
				t.Fatalf("FindByPath(%q) err: %v", tc.wantRoute, err)
			}
		})
	}
}
