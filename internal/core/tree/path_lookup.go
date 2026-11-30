package tree

// PathLookup helpers for LookupPath()
type PathSegment struct {
	Slug   string    `json:"slug"`
	Exists bool      `json:"exists"`
	Kind   *NodeKind `json:"kind,omitempty"`
	Title  *string   `json:"title,omitempty"`
	ID     *string   `json:"id,omitempty"`
}

type PathLookup struct {
	Path      string        `json:"path"`
	Segments  []PathSegment `json:"segments"`
	Exists    bool          `json:"exists"`
	CanCreate bool          `json:"canCreate"`
	// Blocked is the first missing segment the tree refuses to create and the
	// slug rule it breaks, when CanCreate is false for a path that does not
	// exist. Callers that report the reason use it instead of re-checking the
	// slug rules. It is not part of the lookup endpoint's JSON.
	Blocked *BlockedSegment `json:"-"`
}

// BlockedSegment is a path segment the tree refuses to create.
type BlockedSegment struct {
	Slug string // the segment as given
	Err  error  // the slug rule it breaks (ErrSlugReserved for a name reserved at the root)
}
