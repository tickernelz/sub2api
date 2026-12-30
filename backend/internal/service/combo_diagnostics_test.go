package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func comboMetricsFixture(model string, attempts, successes int64, latency float64) ComboTargetMetrics {
	rate := float64(successes) / float64(attempts)
	return ComboTargetMetrics{GroupID: 1, ModelID: model, Attempts: attempts, Successes: successes, SuccessRate: &rate, LatencyP50Ms: &latency}
}

func TestComboAdviceFollowsMeasuredDifferences(t *testing.T) {
	targets := []ComboTarget{{GroupID: 1, ModelID: "a"}, {GroupID: 1, ModelID: "b"}}
	for name, test := range map[string]struct {
		first, second ComboTargetMetrics
		advice        string
	}{
		"more errors":     {comboMetricsFixture("a", 100, 70, 900), comboMetricsFixture("b", 100, 98, 900), ComboAdviceErrors},
		"much slower":     {comboMetricsFixture("a", 100, 98, 5000), comboMetricsFixture("b", 100, 98, 900), ComboAdviceLatency},
		"too few samples": {comboMetricsFixture("a", 5, 0, 900), comboMetricsFixture("b", 100, 98, 900), ""},
		"healthy":         {comboMetricsFixture("a", 100, 99, 900), comboMetricsFixture("b", 100, 98, 800), ""},
	} {
		t.Run(name, func(t *testing.T) {
			arranged := arrangeComboMetrics(targets, []ComboTargetMetrics{test.second, test.first})
			require.Equal(t, []string{"a", "b"}, []string{arranged[0].ModelID, arranged[1].ModelID})
			require.Equal(t, test.advice, arranged[0].Advice)
			require.Empty(t, arranged[1].Advice)
		})
	}
}

func TestComboMetricsKeepUnusedAndRemovedModels(t *testing.T) {
	arranged := arrangeComboMetrics([]ComboTarget{{GroupID: 1, ModelID: "current"}}, []ComboTargetMetrics{comboMetricsFixture("removed", 10, 10, 1)})
	require.Len(t, arranged, 2)
	require.Equal(t, 1, arranged[0].Position)
	require.Zero(t, arranged[0].Attempts)
	require.Equal(t, "removed", arranged[1].ModelID)
	require.Zero(t, arranged[1].Position)
}
