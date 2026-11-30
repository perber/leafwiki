package tree

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/gosimple/slug"
)

// reservedSlugs are invalid at every level of the tree. index is the file
// name of a section's own content (<dir>/index.md), and a relative assets/...
// link is read as an asset link at any depth. Route names only collide at the
// top level; the tree does not know them and gets them from the composition
// root (NewSlugService, ADR-0027).
// TestSlugService_ReservedSlugs_AreStructuralNames (slug_service_test.go)
// derives these from indexFilename and markdown.AssetLinkPrefix.
var reservedSlugs = map[string]bool{
	"assets": true,
	"index":  true,
}

// SlugService generates and checks slugs. Besides reservedSlugs it enforces
// the names reserved only directly under the root, which it gets at
// construction and never changes afterwards.
type SlugService struct {
	// rootReserved are the names a page directly under the root may not take,
	// where they are the first segment of a route (/static, /settings, ...).
	// Below the root they are ordinary slugs. Unlike reservedSlugs they are
	// enforced only when a page gets the slug at the root (create, rename,
	// move), so an existing top-level page with such a slug keeps loading and
	// stays editable.
	rootReserved map[string]bool
}

// NewSlugService returns a SlugService that reserves rootReserved directly
// under the root, case-insensitively. nil reserves only the structural names
// (reservedSlugs). The names reserved directly under the root are supplied by
// the caller; production builds one instance in the composition root
// (ADR-0027).
func NewSlugService(rootReserved []string) *SlugService {
	names := make(map[string]bool, len(rootReserved))
	for _, name := range rootReserved {
		lower := strings.ToLower(name)
		// Structural names are invalid everywhere already; keeping them out
		// leaves their error (IsValidSlug) as it is.
		if !isStructural(lower) {
			names[lower] = true
		}
	}
	return &SlugService{rootReserved: names}
}

// isStructural reports whether slug is reserved at every level, in any case.
func isStructural(slug string) bool {
	return reservedSlugs[strings.ToLower(slug)]
}

// isRootReserved reports whether slug may not be used directly under the root.
func (s *SlugService) isRootReserved(slug string) bool {
	return s.rootReserved[strings.ToLower(slug)]
}

// IsReservedAtRoot reports whether a new page directly under the root may not
// get slug: a name reserved at every level or one reserved only at the root.
func (s *SlugService) IsReservedAtRoot(slug string) bool {
	return isStructural(slug) || s.isRootReserved(slug)
}

// RootReservedSlugs returns the names reserved only directly under the root,
// sorted, in a new slice.
func (s *SlugService) RootReservedSlugs() []string {
	return slices.Sorted(maps.Keys(s.rootReserved))
}

// ValidateSlugChange returns ErrSlugReserved when page gets slug directly under
// parent and slug is reserved there: a structural name (reservedSlugs) under
// any parent, which is also ErrSlugStructural, or a name reserved only at the
// root. page is nil for a new page;
// a rename passes page.Parent, a move the new parent and page.Slug. A page
// that keeps its parent and its slug, in any case, gets nothing new, so a
// page that predates a reservation stays editable and sortable.
// This is the only place of that rule: the tree enforces it on every write,
// and use cases ask it first to report a field error. Apart from the
// structural names it does not check IsValidSlug: the pattern is not a
// reservation, and use cases check it before this.
func (s *SlugService) ValidateSlugChange(parent, page *PageNode, slug string) error {
	if parent == nil {
		return nil
	}
	structural := isStructural(slug)
	if !structural && (parent.ID != "root" || !s.isRootReserved(slug)) {
		return nil
	}
	if page != nil && page.Parent != nil && page.Parent.ID == parent.ID && strings.EqualFold(page.Slug, slug) {
		return nil
	}
	if structural {
		return &structuralSlugError{slug: slug}
	}
	return fmt.Errorf("slug '%s' is reserved at the top level: %w", slug, ErrSlugReserved)
}

// defaultSlug is used when a title yields no usable characters.
const defaultSlug = "page"

var slugPattern = regexp.MustCompile(`^[a-zA-Z0-9_]+(-[a-zA-Z0-9_]+)*$`)

// GenerateUniqueChildSlug returns a slug that is both valid and unique under the given parent.
// Use this when creating or renaming a page in the actual tree, where sibling collisions matter.
func (s *SlugService) GenerateUniqueChildSlug(parent *PageNode, currentID, desired string) string {
	slug := normalizeSlug(desired)
	if slug == "" {
		// A title made only of symbols (e.g. a lone emoji while typing) normalizes to "".
		// Suffixing "" gives "-1", "-2"… which never pass IsValidSlug: the loop below
		// would spin forever and pin a CPU core per request.
		slug = defaultSlug
	}
	original := slug
	i := 1

	for hasSlugConflict(parent, currentID, slug) || s.ValidateChildSlug(parent, slug) != nil {
		slug = fmt.Sprintf("%s-%d", original, i)
		i++
	}

	return slug
}

// IsValidSlug checks if the slug is valid according to our rules
// Rules:
// - Must not be empty
// - Must not be a reserved slug (case-insensitive)
// - Must contain only letters, numbers, hyphens and underscores
// - Must not start or end with a hyphen
func (s *SlugService) IsValidSlug(slug string) error {
	if slug == "" {
		return errors.New("slug must not be empty")
	}

	// Check for reserved slugs (case-insensitive)
	if isStructural(slug) {
		return &structuralSlugError{slug: slug}
	}

	if !slugPattern.MatchString(slug) {
		return errors.New("slug must contain only letters, numbers, hyphens and underscores")
	}

	if strings.HasPrefix(slug, "-") || strings.HasSuffix(slug, "-") {
		return errors.New("slug must not start or end with a hyphen")
	}

	return nil
}

// ValidateChildSlug checks slug for a new page directly under parent: the
// rules of IsValidSlug plus the names reserved only at the root.
func (s *SlugService) ValidateChildSlug(parent *PageNode, slug string) error {
	if err := s.IsValidSlug(slug); err != nil {
		return err
	}
	return s.ValidateSlugChange(parent, nil, slug)
}

// GenerateValidSlug returns the first valid slug for the desired value.
// Unlike GenerateUniqueChildSlug, this only enforces slug rules and reserved words.
// It does not check for collisions in the tree because no parent context is involved.
func (s *SlugService) GenerateValidSlug(desired string) string {
	return s.GenerateValidSlugAt(desired, false)
}

// GenerateValidSlugAt is GenerateValidSlug for a slug whose level is known
// without a parent node, as in imports: atRoot also avoids the names reserved
// directly under the root.
func (s *SlugService) GenerateValidSlugAt(desired string, atRoot bool) string {
	slug := normalizeSlug(desired)
	if slug == "" {
		return ""
	}

	original := slug
	i := 1
	for s.IsValidSlug(slug) != nil || (atRoot && s.isRootReserved(slug)) {
		slug = fmt.Sprintf("%s-%d", original, i)
		i++
	}

	return slug
}

// normalizeSlug creates a URL-friendly slug (can be improved)
func normalizeSlug(title string) string {
	return slug.Make(title)
}

// Checks if the given slug already exists among parent's children
func hasSlugConflict(parent *PageNode, currentID string, slug string) bool {
	for _, child := range parent.Children {
		if strings.EqualFold(child.Slug, slug) && child.ID != currentID {
			return true
		}
	}
	return false
}

func (s *SlugService) NormalizePath(path string, validate bool) (string, error) {
	segments := make([]string, 0)

	for _, segment := range strings.Split(path, string("/")) {

		if segment == "" {
			continue
		}

		if validate {
			// normalize first and then validate
			// the validation will ensure that the segment is a proper slug
			seg := normalizeSlug(segment)
			if err := s.IsValidSlug(seg); err != nil {
				return "", fmt.Errorf("segment '%s' is not a valid slug: %v", segment, err)
			}
			segment = seg
		} else {
			segment = normalizeSlug(segment)
		}
		segments = append(segments, segment)
	}
	return strings.Join(segments, string("/")), nil
}

func (s *SlugService) NormalizeFilename(filename string) string {
	ext := filepath.Ext(filename)
	base := filename[:len(filename)-len(ext)]
	return normalizeSlug(base) + ext
}

// NormalizePathToValidSlugs converts a slash-separated source path into valid route segments.
// This is used by imports before pages exist in the tree, so it must not depend on sibling lookups.
// atRoot says the path starts directly under the root, so its first segment also avoids the
// names reserved there.
func (s *SlugService) NormalizePathToValidSlugs(value string, atRoot bool) (string, error) {
	segments := make([]string, 0)

	for _, segment := range strings.Split(value, "/") {
		if segment == "" {
			continue
		}

		safe := s.GenerateValidSlugAt(segment, atRoot && len(segments) == 0)
		if safe == "" {
			return "", fmt.Errorf("segment '%s' is not a valid slug: slug must not be empty", segment)
		}
		segments = append(segments, safe)
	}

	return strings.Join(segments, "/"), nil
}

// NormalizeFilenameToValidSlug normalizes the basename of a file into a valid page slug
// while keeping the original extension intact. atRoot says the page lands directly under
// the root.
func (s *SlugService) NormalizeFilenameToValidSlug(filename string, atRoot bool) (string, error) {
	ext := filepath.Ext(filename)
	base := filename[:len(filename)-len(ext)]
	safe := s.GenerateValidSlugAt(base, atRoot)
	if safe == "" {
		return "", fmt.Errorf("filename '%s' is not a valid slug: slug must not be empty", filename)
	}
	return safe + ext, nil
}

func (s *SlugService) GenerateUniqueFilename(existing []string, desired string) string {
	ext := filepath.Ext(desired)
	base := desired[:len(desired)-len(ext)]
	slugged := normalizeSlug(base)
	name := slugged + ext
	i := 1

	// Check conflicts in existing list
	conflicts := make(map[string]bool)
	for _, f := range existing {
		conflicts[f] = true
	}
	for conflicts[name] {
		name = fmt.Sprintf("%s-%d%s", slugged, i, ext)
		i++
	}

	return name
}
