//go:build unit

package service

import (
	"errors"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestHeartbeatsKeepReasoningReplayable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	write := func(text string) int {
		n, err := c.Writer.WriteString(text)
		require.NoError(t, err)
		return n
	}
	KeepUpstreamOutputReplayable(c, write(":\n\n"))
	require.False(t, UpstreamOutputReplayable(c))

	write("reasoning")
	markUpstreamOutputReplayable(c, rawChatResume{id: "first"})
	KeepUpstreamOutputReplayable(c, write(":\n\n"))
	resume, ok := resumedChatOutput(c)
	require.True(t, ok)
	require.Equal(t, "first", resume.id)

	write("answer")
	KeepUpstreamOutputReplayable(c, write(":\n\n"))
	require.False(t, UpstreamOutputReplayable(c))
}

func TestUpstreamReadFailureOffersTheNextAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, tc := range map[string]struct {
		cause                     error
		managed, reasoning, moves bool
	}{
		"reset before output":     {io.ErrUnexpectedEOF, true, false, true},
		"reset after reasoning":   {io.ErrUnexpectedEOF, true, true, true},
		"idle after reasoning":    {errAnthropicNativeStreamIdle, true, true, true},
		"idle before output":      {errAnthropicNativeStreamIdle, true, false, false},
		"outside a failover loop": {io.ErrUnexpectedEOF, false, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			if tc.managed {
				setUpstreamQuickRetryAvailable(c, false)
			}
			if tc.reasoning {
				_, err := c.Writer.WriteString("reasoning")
				require.NoError(t, err)
				markUpstreamOutputReplayable(c, rawChatResume{})
			}
			err := upstreamReadQuickRetryError(c, tc.cause)
			if !tc.moves {
				require.NoError(t, err)
				return
			}
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.True(t, failover.ShouldRetryNextAccount())
			idle := tc.cause == errAnthropicNativeStreamIdle
			require.Equal(t, idle, failover.SkipQuickRetry)
			require.Equal(t, idle, errors.Is(err, errAnthropicNativeStreamIdle))
		})
	}
}
