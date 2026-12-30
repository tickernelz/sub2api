package service

import (
	"context"
	_ "embed"
	"time"
)

//go:embed testdata/model_registry.json
var modelRegistryTestData string

// The fixture is a trimmed copy of models.dev, so Codex model lists see the levels published there.
func init() {
	registry := NewModelRegistry(fakeRegistryRemote{body: modelRegistryTestData}, "")
	snapshot, err := parseModelRegistry([]byte(modelRegistryTestData), time.Unix(0, 0))
	if err != nil {
		panic(err)
	}
	registry.snapshot.Store(snapshot)
	SetCodexModelRegistry(registry)
}

type fakeRegistryRemote struct {
	PricingRemoteClient
	body string
	err  error
}

func (f fakeRegistryRemote) FetchPricingJSON(context.Context, string) ([]byte, error) {
	return []byte(f.body), f.err
}
