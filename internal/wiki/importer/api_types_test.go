package importer

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/tree"
	coreimporter "github.com/perber/wiki/internal/importer"
)

func marshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

// fullPlanState is a plan state with every optional field set, so a parity
// check covers each key and its position.
func fullPlanState() *coreimporter.CurrentPlanState {
	existingID := "page-1"
	execErr := "plan is stale"
	itemErr := "could not create page"
	current := "dir/b.md"
	started := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	finished := started.Add(time.Minute)
	return &coreimporter.CurrentPlanState{
		ID:       "plan-1",
		TreeHash: "hash-before",
		Items: []coreimporter.PlanItem{
			{SourcePath: "index.md", TargetPath: "docs", Title: "Docs", DesiredSlug: "docs", Kind: tree.NodeKindSection,
				Exists: true, ExistingID: &existingID, Action: coreimporter.PlanActionUpdate, Conflicts: []string{"conflict"}, Notes: []string{"note"}},
			{SourcePath: "dir/b.md", TargetPath: "docs/dir/b", Title: "B", DesiredSlug: "b", Kind: tree.NodeKindPage,
				Action: coreimporter.PlanActionCreate, Conflicts: []string{}, Notes: []string{}},
		},
		Errors:          []string{"could not import resource"},
		ExecutionStatus: coreimporter.ExecutionStatusFailed,
		CancelRequested: true,
		ExecutionResult: &coreimporter.ExecutionResult{
			ImportedCount: 1, UpdatedCount: 2, SkippedCount: 3,
			Items: []coreimporter.ExecutionItemResult{
				{SourcePath: "index.md", TargetPath: "docs", Action: coreimporter.ExecutionActionUpdated, Notes: []string{"note"}},
				{SourcePath: "dir/b.md", TargetPath: "docs/dir/b", Action: coreimporter.ExecutionActionSkipped, Error: &itemErr},
			},
			TreeHash: "hash-after", TreeHashBefore: "hash-before",
		},
		ExecutionError: &execErr,
		ExecutionProgress: coreimporter.ExecutionProgress{
			ProcessedItems: 1, TotalItems: 2, CurrentItemSourcePath: &current, StartedAt: &started, FinishedAt: &finished,
		},
	}
}

// TestImportPlanResponse_MarshalsLikeCoreState pins that the named response
// sends the same bytes as the core plan state it is mapped from.
func TestImportPlanResponse_MarshalsLikeCoreState(t *testing.T) {
	tests := []struct {
		name  string
		state *coreimporter.CurrentPlanState
	}{
		{"every field set", fullPlanState()},
		{"zero state", &coreimporter.CurrentPlanState{}},
		{"no state", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := marshalJSON(t, newImportPlanResponse(tt.state))
			want := marshalJSON(t, tt.state)
			if string(got) != string(want) {
				t.Errorf("response =\n%s\nwant\n%s", got, want)
			}
		})
	}
}
