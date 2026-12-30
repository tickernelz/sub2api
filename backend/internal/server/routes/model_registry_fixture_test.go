package routes

import (
	"context"
	"os"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type fileModelRegistry struct{ service.PricingRemoteClient }

func (fileModelRegistry) FetchPricingJSON(context.Context, string) ([]byte, error) {
	return os.ReadFile("../../service/testdata/model_registry.json")
}

var testModelRegistry *service.ModelRegistry

func init() {
	dir, err := os.MkdirTemp("", "model-registry")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	testModelRegistry = service.NewModelRegistry(fileModelRegistry{}, dir)
	if err := testModelRegistry.Refresh(context.Background()); err != nil {
		panic(err)
	}
	service.SetCodexModelRegistry(testModelRegistry)
}
