package auth

import (
	"bytes"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	httpinternal "github.com/perber/wiki/internal/http"
	"github.com/perber/wiki/internal/iframeembed"
	"github.com/perber/wiki/internal/pagedisplay"
	"github.com/perber/wiki/internal/publicaccess"
)

// Every ConfigFieldsProvider is merged into /api/config flat, after the
// built-in fields; a field named like a built-in or like another provider's
// field would silently replace it. This pins that no name is shared. A new
// provider registered in the composition root adds its row here.
func TestConfigFields_NamesAreUniqueAcrossBuiltInsAndProviders(t *testing.T) {
	base := baseConfig(httpinternal.RouterOptions{PublicAccess: publicaccess.Fixed(false)})
	if len(base) == 0 {
		t.Fatal("baseConfig returned no fields")
	}
	sources := []struct {
		name   string
		fields map[string]any
	}{
		{name: "built-in", fields: base},
		{name: "pagedisplay", fields: pagedisplay.Fixed(pagedisplay.Defaults()).ConfigFields()},
		{name: "iframeembed", fields: iframeembed.Fixed(nil).ConfigFields()},
	}
	owner := map[string]string{}
	for _, src := range sources {
		if len(src.fields) == 0 {
			t.Errorf("%s returned no fields", src.name)
		}
		for key := range src.fields {
			if prev, ok := owner[key]; ok {
				t.Errorf("/api/config field %q of %s collides with %s", key, src.name, prev)
				continue
			}
			owner[key] = src.name
		}
	}
}

// staticConfigFields is a ConfigFieldsProvider with fixed fields.
type staticConfigFields map[string]any

func (s staticConfigFields) ConfigFields() map[string]any { return s }

// A provider field named like a built-in (or like an earlier provider's
// field) must not replace it: the existing value wins and the clash is
// logged once per key, not on every request.
func TestConfigFieldMerger_KeyClash_KeepsExistingValueAndWarnsOnce(t *testing.T) {
	var logs bytes.Buffer
	merger := newConfigFieldMerger(slog.New(slog.NewTextHandler(&logs, nil)))
	providers := []httpinternal.ConfigFieldsProvider{
		staticConfigFields{"publicAccess": true, "featureA": "a"},
		staticConfigFields{"featureA": "shadow", "featureB": 2},
	}

	for request := 1; request <= 2; request++ {
		config := gin.H{"publicAccess": false}
		merger.merge(config, providers)

		want := gin.H{"publicAccess": false, "featureA": "a", "featureB": 2}
		if !reflect.DeepEqual(config, want) {
			t.Fatalf("request %d: merged config = %v, want %v", request, config, want)
		}
	}
	for _, key := range []string{"publicAccess", "featureA"} {
		if got := strings.Count(logs.String(), "key="+key); got != 1 {
			t.Errorf("warnings for %s = %d, want 1; log:\n%s", key, got, logs.String())
		}
	}
	if strings.Contains(logs.String(), "key=featureB") {
		t.Errorf("warned about featureB, which clashes with nothing; log:\n%s", logs.String())
	}
}
