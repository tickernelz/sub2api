//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSchedulingPlatforms(t *testing.T) {
	require.Equal(t, []string{PlatformOpenAI, PlatformExperiential}, SchedulingPlatforms(PlatformOpenAI))
	require.Equal(t, []string{PlatformExperiential}, SchedulingPlatforms(PlatformExperiential), "experiential buckets never borrow OpenAI accounts")
	require.Equal(t, []string{PlatformGrok}, SchedulingPlatforms(PlatformGrok))
	require.Equal(t, []string{PlatformKimi}, SchedulingPlatforms(PlatformKimi))
}

func TestExpandSchedulingPlatforms(t *testing.T) {
	require.Equal(t, []string{PlatformOpenAI, PlatformExperiential},
		ExpandSchedulingPlatforms([]string{PlatformOpenAI}), "an OpenAI query also selects Experiential accounts")
	require.Equal(t, []string{PlatformOpenAI, PlatformExperiential, PlatformAntigravity},
		ExpandSchedulingPlatforms([]string{PlatformOpenAI, PlatformAntigravity}), "mixed buckets keep their extra platform last")
	require.Equal(t, []string{PlatformOpenAI, PlatformExperiential},
		ExpandSchedulingPlatforms([]string{PlatformOpenAI, PlatformExperiential}), "no duplicates")
	require.Empty(t, ExpandSchedulingPlatforms(nil))
}
