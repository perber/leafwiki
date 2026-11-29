package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sharederrors "github.com/perber/wiki/internal/core/shared/errors"
	"github.com/perber/wiki/internal/core/tree"
	coresearch "github.com/perber/wiki/internal/search"
	coretags "github.com/perber/wiki/internal/tags"
	"github.com/perber/wiki/internal/test_utils"
)

func setupSearchUseCaseForTags(t *testing.T) (*SearchUseCase, *coretags.TagsService, *tree.TreeService) {
	t.Helper()

	dir := t.TempDir()

	treeSvc := tree.NewTreeService(dir, tree.NewSlugService(nil))
	if err := treeSvc.LoadTree(); err != nil {
		t.Fatalf("LoadTree: %v", err)
	}

	index, err := coresearch.NewSQLiteIndex(dir)
	if err != nil {
		t.Fatalf("NewSQLiteIndex: %v", err)
	}
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(index.Close, t) })

	tagsStore, err := coretags.NewTagsStore(dir)
	if err != nil {
		t.Fatalf("NewTagsStore: %v", err)
	}
	t.Cleanup(func() { test_utils.WrapCloseWithErrorCheck(tagsStore.Close, t) })

	tagsSvc := coretags.NewTagsService(tagsStore)
	return NewSearchUseCase(index, tagsSvc, treeSvc, slog.Default()), tagsSvc, treeSvc
}

func TestSearchUseCase_Execute_TagOnlySearchEscapesTitle(t *testing.T) {
	uc, tagsSvc, treeSvc := setupSearchUseCaseForTags(t)
	addSearchPage(t, treeSvc, tagsSvc, uc.index, searchPage{
		title: `<img src=x onerror="alert(1)">`, slug: "tagged-title", body: "# Page body", tags: []string{"docs"},
	})

	out, err := uc.Execute(context.Background(), SearchInput{
		Tags:  []string{"docs"},
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if out.Result == nil || len(out.Result.Items) != 1 {
		t.Fatalf("expected 1 result item, got %#v", out.Result)
	}

	got := out.Result.Items[0].Title
	if got != "&lt;img src=x onerror=&#34;alert(1)&#34;&gt;" {
		t.Fatalf("escaped title = %q", got)
	}
}

// TestSearchUseCase_Execute_RejectsOverLongQueries pins the query caps: at
// most maxQueryRunes runes after trimming and maxQueryTerms search terms.
// The use case runs without an index, so a query that passes the caps gets
// search_unavailable and one that is rejected proves the check runs before
// any SQL.
func TestSearchUseCase_Execute_RejectsOverLongQueries(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		tags     []string
		wantCode string
	}{
		{name: "many short words", query: strings.Repeat("pi ", 50), wantCode: ErrCodeSearchQueryTooLong},
		{name: "12 terms pass", query: strings.TrimSpace(strings.Repeat("pi ", 12)), wantCode: ErrCodeSearchUnavailable},
		{name: "13 terms fail", query: strings.TrimSpace(strings.Repeat("pi ", 13)), wantCode: ErrCodeSearchQueryTooLong},
		{name: "terms split by punctuation count", query: strings.Repeat("a,", 13), wantCode: ErrCodeSearchQueryTooLong},
		{name: "256 runes pass", query: strings.Repeat("a", 256), wantCode: ErrCodeSearchUnavailable},
		{name: "257 runes fail", query: strings.Repeat("a", 257), wantCode: ErrCodeSearchQueryTooLong},
		{name: "length counts runes, not bytes", query: strings.Repeat("ü", 256), wantCode: ErrCodeSearchUnavailable},
		{name: "surrounding spaces don't count", query: "   " + strings.Repeat("a", 256) + "   ", wantCode: ErrCodeSearchUnavailable},
		{name: "tag-only search is unaffected", tags: []string{"docs"}, wantCode: ErrCodeSearchUnavailable},
		{name: "whitespace-only query is not too long", query: strings.Repeat(" ", 300), wantCode: ErrCodeSearchUnavailable},
		{name: "257 multi-byte runes fail", query: strings.Repeat("ü", 257), wantCode: ErrCodeSearchQueryTooLong},
		{name: "256 emoji pass the rune cap", query: strings.Repeat("🙂", 256), wantCode: ErrCodeSearchUnavailable},
		{name: "257 emoji fail the rune cap", query: strings.Repeat("🙂", 257), wantCode: ErrCodeSearchQueryTooLong},
		{name: "12 terms across field kinds pass", query: `(a OR b) NOT title:c,d "e f g" h* i,j k l`, wantCode: ErrCodeSearchUnavailable},
		{name: "13 terms across field kinds fail", query: `(a OR b) NOT title:c,d "e f g" h* i,j k l m`, wantCode: ErrCodeSearchQueryTooLong},
		{name: "13 column filter words fail", query: "title:a,b,c,d,e,f,g,h,i,j,k,l,m", wantCode: ErrCodeSearchQueryTooLong},
		{name: "13 words in one quoted phrase fail", query: `"a b c d e f g h i j k l m"`, wantCode: ErrCodeSearchQueryTooLong},
		{name: "12 terms across a NEAR call and a group pass", query: "NEAR(a b c d e f g) (h i j k l)", wantCode: ErrCodeSearchUnavailable},
		{name: "13 terms across a NEAR call and a group fail", query: "NEAR(a b c d e f g) (h i j k l m)", wantCode: ErrCodeSearchQueryTooLong},
		{name: "13 terms across two NEAR calls and a group fail", query: "NEAR(a b c d e, 3) NEAR(f g h i j) (k l m)", wantCode: ErrCodeSearchQueryTooLong},
		{name: "boolean keywords don't count", query: "a OR b OR c OR d OR e OR f OR g OR h OR i OR j OR k OR l", wantCode: ErrCodeSearchUnavailable},
		{name: "over-long query with tags is still rejected", query: strings.Repeat("pi ", 13), tags: []string{"docs"}, wantCode: ErrCodeSearchQueryTooLong},
	}
	uc := NewSearchUseCase(nil, nil, nil, slog.Default())
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.Execute(context.Background(), SearchInput{Query: tc.query, Tags: tc.tags, Limit: 10})
			loc, ok := sharederrors.AsLocalizedError(err)
			if !ok {
				t.Fatalf("Execute error = %v, want a LocalizedError with code %s", err, tc.wantCode)
			}
			if loc.Code != tc.wantCode {
				t.Errorf("Execute error code = %s, want %s", loc.Code, tc.wantCode)
			}
		})
	}
}

// withSearchTimeout sets searchTimeout for the test and restores it after.
func withSearchTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	previous := searchTimeout
	searchTimeout = d
	t.Cleanup(func() { searchTimeout = previous })
}

// captureLogs sends the default logger to a buffer for the test, without
// timestamps, and restores it after.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// TestSearchUseCase_Execute_ContextEnds pins what a search returns when its
// context ends before the index answers: the search timeout and an expired
// request deadline become search_unavailable and log one warning with the
// query's size but not its text; a canceled request (the client is gone)
// returns context.Canceled and logs nothing.
func TestSearchUseCase_Execute_ContextEnds(t *testing.T) {
	const query = "secret words"
	tests := []struct {
		name     string
		timeout  time.Duration
		ctx      func(t *testing.T) context.Context
		wantCode string
		wantErr  error
		wantLog  string
	}{
		{
			name:     "search timeout elapses",
			timeout:  0,
			ctx:      func(t *testing.T) context.Context { return t.Context() },
			wantCode: ErrCodeSearchUnavailable,
			wantLog:  "level=WARN msg=\"search timed out\" component=SearchUseCase queryRunes=12 terms=2\n",
		},
		{
			name:    "request deadline has passed",
			timeout: time.Minute,
			ctx: func(t *testing.T) context.Context {
				ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
				t.Cleanup(cancel)
				return ctx
			},
			wantCode: ErrCodeSearchUnavailable,
			wantLog:  "level=WARN msg=\"search timed out\" component=SearchUseCase queryRunes=12 terms=2\n",
		},
		{
			name:    "client canceled the request",
			timeout: time.Minute,
			ctx: func(t *testing.T) context.Context {
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				return ctx
			},
			wantErr: context.Canceled,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			withSearchTimeout(t, tc.timeout)
			uc, _, _ := setupSearchUseCaseForTags(t)
			if err := uc.index.IndexPage("docs/a", "docs/a.md", "a", "A", tree.NodeKindPage, query); err != nil {
				t.Fatalf("IndexPage: %v", err)
			}
			logs := captureLogs(t)
			uc = NewSearchUseCase(uc.index, uc.tags, uc.tree, slog.Default())

			out, err := uc.Execute(tc.ctx(t), SearchInput{Query: query, Limit: 10})

			if out != nil {
				t.Errorf("Execute output = %#v, want nil", out)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("Execute error = %v, want %v", err, tc.wantErr)
				}
			} else if loc, ok := sharederrors.AsLocalizedError(err); !ok || loc.Code != tc.wantCode {
				t.Errorf("Execute error = %v, want a LocalizedError with code %s", err, tc.wantCode)
			}
			if got := logs.String(); got != tc.wantLog {
				t.Errorf("logs = %q, want %q", got, tc.wantLog)
			}
		})
	}
}

// facetString renders tag facets as "tag:count" pairs in their order.
func facetString(facets []coresearch.SearchTagFacet) string {
	parts := make([]string, 0, len(facets))
	for _, f := range facets {
		parts = append(parts, f.Tag+":"+strconv.Itoa(f.Count))
	}
	return strings.Join(parts, " ")
}

// TestSearchUseCase_Execute_TagFacetsFollowTheTagFilter pins that the facets
// of a text query with a tag filter count only the matches inside the filter,
// now that the facet read runs beside the result page.
func TestSearchUseCase_Execute_TagFacetsFollowTheTagFilter(t *testing.T) {
	uc, tagsSvc, treeSvc := setupSearchUseCaseForTags(t)
	for _, p := range searchPages {
		addSearchPage(t, treeSvc, tagsSvc, uc.index, p)
	}
	addSearchPage(t, treeSvc, tagsSvc, uc.index, searchPage{"Other", "other", "Nothing relevant.", []string{"frontend", "misc"}})

	tests := []struct {
		name       string
		query      string
		tags       []string
		limit      int
		offset     int
		wantCount  int
		wantFacets string
	}{
		{name: "no filter", query: "components", wantCount: 3, wantFacets: "frontend:2 react:1 vue:1"},
		{name: "shared tag", query: "components", tags: []string{"frontend"}, wantCount: 2, wantFacets: "frontend:2 react:1 vue:1"},
		{name: "single tag", query: "components", tags: []string{"react"}, wantCount: 1, wantFacets: "frontend:1 react:1"},
		{name: "tag whose pages don't match", query: "components", tags: []string{"misc"}, wantCount: 0, wantFacets: ""},
		{name: "tag no page has", query: "components", tags: []string{"nope"}, wantCount: 0, wantFacets: ""},
		{name: "tag no page has, empty query", tags: []string{"nope"}, wantCount: 0, wantFacets: ""},
		{name: "known tag and a tag no page has", query: "components", tags: []string{"frontend", "nope"}, wantCount: 0, wantFacets: ""},
		{name: "known tag and a tag no page has, empty query", tags: []string{"frontend", "nope"}, wantCount: 0, wantFacets: ""},
		{name: "tag no page has, with offset", query: "components", tags: []string{"nope"}, offset: 2, wantCount: 0, wantFacets: ""},
		{name: "tag no page has, mixed case and spaces", query: "components", tags: []string{" NoPe "}, wantCount: 0, wantFacets: ""},
		{name: "known tag in mixed case and spaces", query: "components", tags: []string{" FrontEnd "}, wantCount: 2, wantFacets: "frontend:2 react:1 vue:1"},
		{name: "blank tags are no filter", query: "components", tags: []string{"", "  ", "\t"}, wantCount: 3, wantFacets: "frontend:2 react:1 vue:1"},
		{name: "blank tags and empty query", tags: []string{"  "}, wantCount: 0, wantFacets: ""},
		{name: "facets cover matches beyond the page", query: "components", limit: 1, wantCount: 3, wantFacets: "frontend:2 react:1 vue:1"},
		{name: "substring-only match", query: "ponent", tags: []string{"frontend"}, wantCount: 2, wantFacets: "frontend:2 react:1 vue:1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			limit := tc.limit
			if limit == 0 {
				limit = 10
			}
			out, err := uc.Execute(t.Context(), SearchInput{Query: tc.query, Tags: tc.tags, Offset: tc.offset, Limit: limit})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if out.Result.Count != tc.wantCount {
				t.Errorf("count = %d, want %d", out.Result.Count, tc.wantCount)
			}
			if got := facetString(out.Result.TagFacets); got != tc.wantFacets {
				t.Errorf("facets = %q, want %q", got, tc.wantFacets)
			}
		})
	}
}

// TestSearchUseCase_Execute_ConcurrentRequestsAgree runs many searches at once
// (meant for -race): each must get the same items and facets a lone search
// gets, so the two reads of one request never mix with another's.
func TestSearchUseCase_Execute_ConcurrentRequestsAgree(t *testing.T) {
	uc, tagsSvc, treeSvc := setupSearchUseCaseForTags(t)
	for _, p := range searchPages {
		addSearchPage(t, treeSvc, tagsSvc, uc.index, p)
	}
	inputs := []SearchInput{
		{Query: "components", Limit: 10},
		{Query: "components", Tags: []string{"react"}, Limit: 10},
		{Query: "hooks", Limit: 10},
		{Query: "ponent", Limit: 1},
		{Query: "nomatch", Limit: 10},
	}
	render := func(out *SearchOutput) string {
		ids := make([]string, 0, len(out.Result.Items))
		for _, item := range out.Result.Items {
			ids = append(ids, item.PageID)
		}
		return strconv.Itoa(out.Result.Count) + "|" + strings.Join(ids, ",") + "|" + facetString(out.Result.TagFacets)
	}
	want := make([]string, len(inputs))
	for i, in := range inputs {
		out, err := uc.Execute(t.Context(), in)
		if err != nil {
			t.Fatalf("Execute(%+v): %v", in, err)
		}
		want[i] = render(out)
	}

	var wg sync.WaitGroup
	errs := make(chan string, 40)
	for g := range 8 {
		wg.Go(func() {
			for r := range 5 {
				i := (g + r) % len(inputs)
				out, err := uc.Execute(t.Context(), inputs[i])
				if err != nil {
					errs <- fmt.Sprintf("Execute(%+v): %v", inputs[i], err)
					continue
				}
				if got := render(out); got != want[i] {
					errs <- fmt.Sprintf("Execute(%+v) = %q, want %q", inputs[i], got, want[i])
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestSearchUseCase_Execute_EndedContextLeavesNoGoroutine pins that searches
// whose reads fail (timeout, canceled client) return the mapped error, log the
// timeout once per search, not once per read, and leave the goroutine count
// at its baseline. With an ended context the facet read returns at once, so
// the count alone would not catch a missing wait for it; Execute's
// <-facetsDone is what guarantees that.
func TestSearchUseCase_Execute_EndedContextLeavesNoGoroutine(t *testing.T) {
	uc, _, _ := setupSearchUseCaseForTags(t)
	if err := uc.index.IndexPage("docs/a", "docs/a.md", "a", "A", tree.NodeKindPage, "secret words"); err != nil {
		t.Fatalf("IndexPage: %v", err)
	}
	logs := captureLogs(t)
	uc = NewSearchUseCase(uc.index, uc.tags, uc.tree, slog.Default())

	// Warm the pool so its goroutines are counted in the baseline.
	if _, err := uc.Execute(t.Context(), SearchInput{Query: "secret", Limit: 10}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	baseline := runtime.NumGoroutine()

	const rounds = 50
	withSearchTimeout(t, 0)
	for range rounds {
		_, err := uc.Execute(t.Context(), SearchInput{Query: "secret", Limit: 10})
		if loc, ok := sharederrors.AsLocalizedError(err); !ok || loc.Code != ErrCodeSearchUnavailable {
			t.Fatalf("Execute with timeout 0 = %v, want %s", err, ErrCodeSearchUnavailable)
		}
	}
	withSearchTimeout(t, time.Minute)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for range rounds {
		if _, err := uc.Execute(canceled, SearchInput{Query: "secret", Limit: 10}); !errors.Is(err, context.Canceled) {
			t.Fatalf("Execute with canceled ctx = %v, want context.Canceled", err)
		}
	}

	if got := strings.Count(logs.String(), `msg="search timed out"`); got != rounds {
		t.Errorf("timeout warnings = %d, want one per timed-out search (%d)", got, rounds)
	}
	// Execute waits for the facet goroutine, so the count must be back at the
	// baseline right away; a short grace covers unrelated runtime goroutines.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseline {
		t.Errorf("goroutines = %d after %d failed searches, want at most the baseline %d", got, 2*rounds, baseline)
	}
}
