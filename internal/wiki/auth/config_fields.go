package auth

import (
	"log/slog"
	"sync"

	"github.com/gin-gonic/gin"
	httpinternal "github.com/perber/wiki/internal/http"
)

// configFieldMerger merges the ConfigFieldsProvider fields into a
// /api/config response. A key that is already set (a built-in field or an
// earlier provider's) keeps its value: a provider must not be able to change
// what a built-in field reports. Each clashing key is logged once per
// process, not on every request.
type configFieldMerger struct {
	log    *slog.Logger
	warned sync.Map // key → struct{}
}

func newConfigFieldMerger(log *slog.Logger) *configFieldMerger {
	return &configFieldMerger{log: log}
}

// merge adds every provider's fields to config, in provider order.
func (m *configFieldMerger) merge(config gin.H, providers []httpinternal.ConfigFieldsProvider) {
	for _, provider := range providers {
		for key, value := range provider.ConfigFields() {
			if _, exists := config[key]; exists {
				if _, already := m.warned.LoadOrStore(key, struct{}{}); !already {
					m.log.Warn("config field already set; provider value ignored", "key", key)
				}
				continue
			}
			config[key] = value
		}
	}
}
