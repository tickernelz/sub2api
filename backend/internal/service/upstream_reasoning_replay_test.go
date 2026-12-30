//go:build unit

package service

import (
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
