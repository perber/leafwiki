package pages

import (
	"errors"

	"github.com/perber/wiki/internal/core/revision"
	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/core/tree"
)

// slugReservedTemplate is the template of a slug reserved directly under the
// root, and the errors.json key the UI translates it with, also when it comes
// as a field error.
const slugReservedTemplate = "slug is reserved at the top level"

// slugStructuralTemplate is the template of a slug reserved at every level
// (tree.ErrSlugStructural) and its errors.json key.
const slugStructuralTemplate = "slug is reserved at every level"

// checkSlugChange asks the tree's rule (SlugService.ValidateSlugChange)
// whether page (nil for a new page) may get slug under parent. A use case with
// a slug or path input passes that field and gets a reserved slug as a field
// error, so the form shows it under the input like the other slug rules; a
// move has no such input and passes "" to get tree.ErrSlugReserved
// (page_slug_reserved). A structural name (tree.ErrSlugStructural) keeps
// IsValidSlug's message as the field error; a move gets page_slug_structural.
// The tree enforces the same rule on the write.
func checkSlugChange(slugs *tree.SlugService, field string, parent, page *tree.PageNode, slug string) error {
	err := slugs.ValidateSlugChange(parent, page, slug)
	if err == nil || field == "" || !errors.Is(err, tree.ErrSlugReserved) {
		return err
	}
	ve := sharederrors.NewValidationErrors()
	if errors.Is(err, tree.ErrSlugStructural) {
		ve.Add(field, err.Error())
	} else {
		ve.Add(field, slugReservedTemplate)
	}
	return ve
}

// parentNode returns the node a page is placed under: the root for a nil,
// empty or "root" ID. An unknown parent gives nil, which checkSlugChange
// accepts; the tree reports the missing parent on the write.
func parentNode(t *tree.TreeService, parentID *string) *tree.PageNode {
	if parentID == nil || *parentID == "" || *parentID == "root" {
		return t.GetTree()
	}
	node, err := t.FindPageByID(*parentID)
	if err != nil {
		return nil
	}
	return node
}

// sanitizeClientVersion rejects the internal VersionUnchecked sentinel so
// external callers cannot bypass optimistic locking by sending the sentinel value.
// Treated as "no version provided" — produces ErrVersionRequired for versioned nodes.
func sanitizeClientVersion(v string) string {
	if v == tree.VersionUnchecked {
		return ""
	}
	return v
}

// collectSubtreeIDs returns all page IDs within a subtree (excluding "root").
func collectSubtreeIDs(node *tree.PageNode) []string {
	var ids []string
	var walk func(n *tree.PageNode)
	walk = func(n *tree.PageNode) {
		if n == nil {
			return
		}
		if n.ID != "root" {
			ids = append(ids, n.ID)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(node)
	return ids
}

// deleteRevisionData removes all revision data for a list of page IDs.
func deleteRevisionData(svc *revision.Service, pageIDs []string) error {
	if svc == nil {
		return nil
	}
	for _, id := range pageIDs {
		if err := svc.DeletePageData(id); err != nil {
			return err
		}
	}
	return nil
}
