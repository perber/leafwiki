package importer

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/perber/wiki/internal/core/tree"
	coreimporter "github.com/perber/wiki/internal/importer"
	"github.com/perber/wiki/internal/test_utils"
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
				{SourcePath: "dir/b.md", TargetPath: "docs/dir/b", Action: coreimporter.ExecutionActionSkipped, Error: &itemErr, Notes: []string{"other note"}},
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
// sends the same bytes as the core plan state it is mapped from when no list
// is empty.
func TestImportPlanResponse_MarshalsLikeCoreState(t *testing.T) {
	tests := []struct {
		name  string
		state *coreimporter.CurrentPlanState
	}{
		{"every field set", fullPlanState()},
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

// TestImportPlanResponse_SendsEmptyListsInsteadOfNull pins that every nil or
// empty list of a plan state is sent as [], the notes of a result item
// included, while existing_id stays null ("no page there yet").
func TestImportPlanResponse_SendsEmptyListsInsteadOfNull(t *testing.T) {
	existingID := "page-1"
	tests := []struct {
		name  string
		state *coreimporter.CurrentPlanState
		want  string
	}{
		{
			"zero state",
			&coreimporter.CurrentPlanState{},
			`{"id":"","tree_hash":"","items":[],"errors":[],"execution_status":"","cancel_requested":false,"processed_items":0,"total_items":0}`,
		},
		{
			"items without conflicts or notes",
			&coreimporter.CurrentPlanState{Items: []coreimporter.PlanItem{
				{SourcePath: "a.md", TargetPath: "a", Title: "A", DesiredSlug: "a", Kind: tree.NodeKindPage, Action: coreimporter.PlanActionCreate},
				{SourcePath: "b.md", TargetPath: "b", Title: "B", DesiredSlug: "b", Kind: tree.NodeKindPage, Exists: true, ExistingID: &existingID, Action: coreimporter.PlanActionUpdate},
			}, Errors: []string{}},
			`{"id":"","tree_hash":"","items":[` +
				`{"source_path":"a.md","target_path":"a","title":"A","desired_slug":"a","kind":"page","exists":false,"existing_id":null,"action":"create","conflicts":[],"notes":[]},` +
				`{"source_path":"b.md","target_path":"b","title":"B","desired_slug":"b","kind":"page","exists":true,"existing_id":"page-1","action":"update","conflicts":[],"notes":[]}` +
				`],"errors":[],"execution_status":"","cancel_requested":false,"processed_items":0,"total_items":0}`,
		},
		{
			"result without items",
			&coreimporter.CurrentPlanState{Items: []coreimporter.PlanItem{}, Errors: []string{}, ExecutionStatus: coreimporter.ExecutionStatusCompleted,
				ExecutionResult: &coreimporter.ExecutionResult{}},
			`{"id":"","tree_hash":"","items":[],"errors":[],"execution_status":"completed","cancel_requested":false,` +
				`"execution_result":{"imported_count":0,"updated_count":0,"skipped_count":0,"items":[],"tree_hash":"","tree_hash_before":""},"processed_items":0,"total_items":0}`,
		},
		{
			"result items without notes",
			&coreimporter.CurrentPlanState{Items: []coreimporter.PlanItem{}, Errors: []string{}, ExecutionStatus: coreimporter.ExecutionStatusCompleted,
				ExecutionResult: &coreimporter.ExecutionResult{Items: []coreimporter.ExecutionItemResult{
					{SourcePath: "a.md", TargetPath: "a", Action: coreimporter.ExecutionActionCreated},
					{SourcePath: "b.md", TargetPath: "b", Action: coreimporter.ExecutionActionCreated, Notes: []string{}},
				}}},
			`{"id":"","tree_hash":"","items":[],"errors":[],"execution_status":"completed","cancel_requested":false,` +
				`"execution_result":{"imported_count":0,"updated_count":0,"skipped_count":0,"items":[` +
				`{"source_path":"a.md","target_path":"a","action":"created","notes":[]},` +
				`{"source_path":"b.md","target_path":"b","action":"created","notes":[]}` +
				`],"tree_hash":"","tree_hash_before":""},"processed_items":0,"total_items":0}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(marshalJSON(t, newImportPlanResponse(tt.state))); got != tt.want {
				t.Errorf("response =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// jsonKeys lists the JSON keys of a struct in the order encoding/json writes
// them; the core state embeds its progress fields, which are flattened.
func jsonKeys(typ reflect.Type) []string {
	var keys []string
	for _, f := range test_utils.JSONFields(typ) {
		keys = append(keys, f.Name)
	}
	return keys
}

// TestImportResponseTypes_KeepTheCoreKeys pins that each response type has
// exactly the keys of the core type it is mapped from, in the same order. The
// byte comparison above only sees keys that are sent, so a key added to the
// core with omitempty would otherwise be dropped from the response unnoticed.
func TestImportResponseTypes_KeepTheCoreKeys(t *testing.T) {
	tests := []struct {
		name           string
		core, response reflect.Type
	}{
		{"plan", reflect.TypeFor[coreimporter.CurrentPlanState](), reflect.TypeFor[ImportPlanResponse]()},
		{"plan item", reflect.TypeFor[coreimporter.PlanItem](), reflect.TypeFor[ImportPlanItemResponse]()},
		{"result", reflect.TypeFor[coreimporter.ExecutionResult](), reflect.TypeFor[ImportResultResponse]()},
		{"result item", reflect.TypeFor[coreimporter.ExecutionItemResult](), reflect.TypeFor[ImportResultItemResponse]()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := jsonKeys(tt.response), jsonKeys(tt.core); !slices.Equal(got, want) {
				t.Errorf("%s keys = %v, want the keys of %s: %v", tt.response, got, tt.core, want)
			}
		})
	}
}
