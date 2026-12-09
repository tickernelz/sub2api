//go:build unit

package service

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFrontendBuiltinPlatformFamilyInSync(t *testing.T) {
	const path = "../../../frontend/src/constants/platformFamily.builtin.json"
	want, err := json.MarshalIndent(BuildSchedulingPlatformFamilies(), "", "  ")
	require.NoError(t, err)
	want = append(want, '\n')

	if os.Getenv("UPDATE_PLATFORM_FAMILY") == "1" {
		require.NoError(t, os.WriteFile(path, want, 0o644))
		return
	}
	got, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("frontend sources not available")
	}
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(got),
		"frontend/src/constants/platformFamily.builtin.json out of sync with service.SchedulingPlatforms; regenerate with UPDATE_PLATFORM_FAMILY=1 go test -tags unit ./internal/service/ -run TestFrontendBuiltinPlatformFamilyInSync")
}
