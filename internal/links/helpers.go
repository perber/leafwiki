package links

import (
	"strings"

	"github.com/perber/wiki/internal/core/markdown"
	"github.com/perber/wiki/internal/core/tree"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// wikilinkSentinelPrefix is the to_path prefix used for broken wiki-link
// records in the link store. It must never collide with real wiki route paths
// (whose segments match ^[a-zA-Z0-9]+(-[a-zA-Z0-9]+)*$).
const wikilinkSentinelPrefix = "wikilink:"

func wikilinkSentinel(target string) string {
	return wikilinkSentinelPrefix + target
}

// IsWikilinkSentinel reports whether a to_path value is a wiki-link sentinel
// (i.e. stored as "wikilink:Title" rather than a real route path).
func IsWikilinkSentinel(toPath string) bool {
	return strings.HasPrefix(toPath, wikilinkSentinelPrefix)
}

// WikilinkTitleFromSentinel extracts the title from a sentinel path.
func WikilinkTitleFromSentinel(toPath string) string {
	return strings.TrimPrefix(toPath, wikilinkSentinelPrefix)
}

// LinkState is the resolution state of a stored link. It is computed on write
// (source save and title reconcile), never on read.
type LinkState int

const (
	// LinkResolved: the target exists and is unique.
	LinkResolved LinkState = 0
	// LinkBroken: the target does not exist.
	LinkBroken LinkState = 1
	// LinkAmbiguous: a [[Title]] matches several pages. Not broken — it shows
	// up as a backlink on every matching page.
	LinkAmbiguous LinkState = 2
)

// classifyTitleMatches is the single rule mapping the number of pages that
// match a wiki-link title to a link state.
func classifyTitleMatches(matches int) LinkState {
	switch matches {
	case 0:
		return LinkBroken
	case 1:
		return LinkResolved
	default:
		return LinkAmbiguous
	}
}

type TargetLink struct {
	TargetPageID   string
	TargetPagePath string
	State          LinkState
}

var markdownParser = goldmark.New()

func isAssetLinkDestination(dest string) bool {
	dest = strings.TrimSpace(dest)
	dest = strings.TrimPrefix(dest, "<")
	dest = strings.TrimSuffix(dest, ">")

	return strings.HasPrefix(dest, "/"+markdown.AssetLinkPrefix) || strings.HasPrefix(dest, markdown.AssetLinkPrefix)
}

// ExtractMarkdownLinks returns the destinations of the page links in content,
// the ones the link index tracks: without query and fragment, and without
// external links (http, https, mailto), fragment-only links and asset links.
// Readers that resolve a page's links outside this package use it, so they
// see the same links the index does.
func ExtractMarkdownLinks(content string) []string {
	links := []string{}
	reader := text.NewReader([]byte(content))
	doc := markdownParser.Parser().Parse(reader)

	err := ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if link, ok := n.(*ast.Link); ok && entering {
			// ignore external links
			dest := string(link.Destination)
			lower := strings.ToLower(dest)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "#") {
				return ast.WalkContinue, nil
			}
			// strip hash fragments
			if idx := strings.Index(dest, "#"); idx != -1 {
				dest = dest[:idx]
			}
			// strip query parameters
			if idx := strings.Index(dest, "?"); idx != -1 {
				dest = dest[:idx]
			}
			if isAssetLinkDestination(dest) {
				return ast.WalkContinue, nil
			}

			links = append(links, dest)
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return []string{}
	}

	return links
}

// ExtractWikiLinkTargets returns all target strings from [[Target]] and
// [[Target|Alias]] syntax found in content. The returned strings are the raw
// target values (may be a title or a "Folder/Title" path hint).
func ExtractWikiLinkTargets(content string) []string {
	wikiLinks := markdown.ParseWikiLinks(content)
	if len(wikiLinks) == 0 {
		return nil
	}
	excluded := NewMarkdownRefactorEngine().collectExcludedRanges(content)
	seen := make(map[string]struct{}, len(wikiLinks))
	targets := make([]string, 0, len(wikiLinks))
	for _, link := range wikiLinks {
		if isExcludedOffset(link.Start, excluded) {
			continue
		}
		target := link.Target
		if target == "" {
			continue
		}
		if _, dup := seen[target]; dup {
			continue
		}
		seen[target] = struct{}{}
		targets = append(targets, target)
	}
	return targets
}

// resolveWikiLinkTargets resolves [[Title]] and [[Folder/Title]] targets.
//
// Every target — including one containing "/" — is tried as a title lookup
// first. A single title match always wins, even for a target like "TCP/IP"
// or "C/C++ Guide" that also happens to look like a route path; this is
// deliberate so a wikilink always prefers the page whose actual title
// matches, rather than silently resolving to an unrelated page that just
// happens to share a slug path. Only when there is NO title match at all is
// a slash-containing target retried as a direct route-path lookup
// ([[Folder/Title]] → /folder/title), which supports nested-path link hints
// that are not real page titles. An ambiguous title match (N>1) is never
// retried as a route path; it is stored as LinkAmbiguous (see
// classifyTitleMatches), never silently resolved via a different mechanism.
func resolveWikiLinkTargets(treeService *tree.TreeService, targets []string) []TargetLink {
	if !treeService.IsLoaded() || len(targets) == 0 {
		return nil
	}

	result := make([]TargetLink, 0, len(targets))
	for _, target := range targets {
		link, _ := resolveWikiLinkTarget(treeService, target)
		result = append(result, link)
	}
	return result
}

// ResolveWikiLinkTarget returns the route path ("/docs/setup") of the one page
// a [[target]] points at, by the rule stored links follow (see
// resolveWikiLinkTargets). ok is false for a broken or ambiguous target and
// before the tree is loaded.
func ResolveWikiLinkTarget(treeService *tree.TreeService, target string) (routePath string, ok bool) {
	link, routePath := resolveWikiLinkTarget(treeService, target)
	if link.State != LinkResolved {
		return "", false
	}
	return routePath, true
}

// resolveWikiLinkTarget resolves one target for resolveWikiLinkTargets and
// also returns the matched page's route path ("" unless resolved). Route
// paths come from the tree's locked lookups, never from a node read after
// the lock is released, and no page file is read.
func resolveWikiLinkTarget(treeService *tree.TreeService, target string) (TargetLink, string) {
	pages, _ := treeService.RoutesByTitle(target) // not loaded: no match, like an empty tree

	// A slash-containing target with NO title match is retried as a direct
	// route-path hint ([[Folder/Title]] → /folder/title).
	if strings.Contains(target, "/") && len(pages) == 0 {
		routePath := strings.TrimPrefix(target, "/")
		if page, err := treeService.RouteByPath(routePath); err == nil {
			resolved := markdown.NormalizeRoutePath(page.RoutePath)
			return TargetLink{
				TargetPageID:   page.ID,
				TargetPagePath: resolved,
				State:          LinkResolved,
			}, resolved
		}
		// Store as a normal broken route path so
		// HealLinksForExactPath can heal it when the page is later
		// created at that path.
		return TargetLink{
			State:          LinkBroken,
			TargetPagePath: "/" + routePath,
		}, ""
	}

	link := TargetLink{
		State:          classifyTitleMatches(len(pages)),
		TargetPagePath: wikilinkSentinel(target),
	}
	if len(pages) == 1 {
		link.TargetPageID = pages[0].ID
		return link, markdown.NormalizeRoutePath(pages[0].RoutePath)
	}
	return link, ""
}

// collectTargetsFromContent extracts and resolves all link targets from a page's
// content — both standard Markdown links and [[Title]] wiki-link syntax.
func collectTargetsFromContent(treeService *tree.TreeService, pagePath string, content string) []TargetLink {
	mdLinks := ExtractMarkdownLinks(content)
	mdTargets := resolveTargetLinks(treeService, pagePath, mdLinks)

	wikiTargets := ExtractWikiLinkTargets(content)
	wikiResolved := resolveWikiLinkTargets(treeService, wikiTargets)

	return append(mdTargets, wikiResolved...)
}

func resolveTargetLinks(tree *tree.TreeService, currentPath string, links []string) []TargetLink {
	if !tree.IsLoaded() {
		return nil
	}

	var targetLinks []TargetLink

	for _, link := range links {
		if isAssetLinkDestination(link) {
			continue
		}

		// resolve link against current path
		resolvedPath, err := markdown.ResolveFolderRelative(currentPath, link)
		if err != nil || resolvedPath == "" {
			continue
		}

		// normalize for lookup (by stripping leading "/")
		normalizedForLookup := strings.TrimPrefix(resolvedPath, "/")
		if normalizedForLookup == "" {
			continue
		}

		// find page by route path
		page, err := tree.FindPageByRoutePath(normalizedForLookup)
		if err == nil && page != nil {
			// found page
			targetLinks = append(targetLinks, TargetLink{
				TargetPageID:   page.ID,
				TargetPagePath: resolvedPath,
				State:          LinkResolved,
			})
		} else {
			// not found, broken link
			targetLinks = append(targetLinks, TargetLink{
				TargetPageID:   "",
				TargetPagePath: resolvedPath,
				State:          LinkBroken,
			})
		}
	}

	return targetLinks
}

func toBacklinkResult(tree *tree.TreeService, backlinks []Backlink) *BacklinkResult {
	var items []BacklinkResultItem
	for _, backlink := range backlinks {
		item := toBacklinkResultItem(tree, backlink)
		items = append(items, item)
	}
	return &BacklinkResult{
		Backlinks: items,
		Count:     len(items),
	}
}

func toBacklinkResultItem(tree *tree.TreeService, backlink Backlink) BacklinkResultItem {
	if !tree.IsLoaded() {
		return BacklinkResultItem{}
	}

	page, err := tree.FindPageByID(backlink.FromPageID)
	if err != nil {
		return BacklinkResultItem{}
	}

	return BacklinkResultItem{
		FromPageID: backlink.FromPageID,
		FromTitle:  backlink.FromTitle,
		FromPath:   page.CalculatePath(),
		ToPageID:   backlink.ToPageID,
		Broken:     backlink.Broken,
	}
}

func toOutgoingLinkResult(tree *tree.TreeService, outgoings []Outgoing) *OutgoingResult {
	var items []OutgoingResultItem
	for _, outgoing := range outgoings {
		item := toOutgoingResultItem(tree, outgoing)
		items = append(items, item)
	}
	return &OutgoingResult{
		Outgoings: items,
		Count:     len(items),
	}
}

func toOutgoingResultItem(tree *tree.TreeService, outgoing Outgoing) OutgoingResultItem {
	displayPath := outgoing.ToPath
	if IsWikilinkSentinel(outgoing.ToPath) {
		displayPath = WikilinkTitleFromSentinel(outgoing.ToPath)
	}
	item := OutgoingResultItem{
		ToPageID:   outgoing.ToPageID,
		ToPath:     displayPath,
		Broken:     outgoing.State == LinkBroken,
		FromPageID: outgoing.FromPageID,
	}

	if outgoing.ToPageID == "" {
		return item
	}

	if !tree.IsLoaded() {
		return item
	}

	toPage, err := tree.FindPageByID(outgoing.ToPageID)
	if err != nil || toPage == nil {
		return item
	}

	item.ToPageTitle = toPage.Title
	return item
}
