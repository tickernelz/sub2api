//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type mlaiOAuthRoundTripFunc func(*http.Request) (*http.Response, error)

func (f mlaiOAuthRoundTripFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestMLAIOAuthStartLoginIncludesLoopbackPortAndLabel(t *testing.T) {
	svc := NewMLAIOAuthService(nil)
	start, err := svc.StartLogin(context.Background(), nil, "", "https://code.ml.ai")
	require.NoError(t, err)
	require.NotEmpty(t, start.LoginID)
	require.NotEmpty(t, start.State)
	require.Equal(t, mlaiLoginSessionTTL, time.Duration(start.ExpiresIn)*time.Second)
	require.Contains(t, start.AuthorizeURL, "https://code.ml.ai/clients/auth?")
	require.Regexp(t, `port=\d+`, start.AuthorizeURL)
	require.Contains(t, start.AuthorizeURL, "surface=laptop")
	require.Contains(t, start.AuthorizeURL, "challenge=")
	require.Contains(t, start.AuthorizeURL, "state=")
	parsed, ok := svc.logins.get(start.LoginID)
	require.True(t, ok)
	require.Equal(t, mlaiLoginDefaultLabel(), parsed.Label)
	require.NotZero(t, parsed.Port)
}

func TestMLAIOAuthCompleteLoginExchangesCallbackURL(t *testing.T) {
	var exchangeBody map[string]any
	svc := NewMLAIOAuthService(nil).WithTransport(mlaiOAuthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &exchangeBody))
		if exchangeBody["action"] == "whoami" {
			return mlaiJSONResponse(http.StatusOK, `{"email":"user@example.com","name":"User"}`), nil
		}
		return mlaiJSONResponse(http.StatusOK, `{"token":"mlaid_device_new","expires":1799000000000,"deviceId":"dev-1","surface":"laptop","label":"lab-1","protocol":1}`), nil
	}))
	start, err := svc.StartLogin(context.Background(), nil, "lab-1", "https://code.ml.ai")
	require.NoError(t, err)
	callback := "https://code.ml.ai/callback?state=" + start.State + "&code=" + strings.Repeat("a", 60)
	result, err := svc.CompleteLogin(context.Background(), start.LoginID, callback, "https://code.ml.ai")
	require.NoError(t, err)
	require.NotNil(t, result.Session)
	require.Equal(t, "mlaid_device_new", result.Session.Token)
	require.Equal(t, "dev-1", result.Session.DeviceID)
	_, ok := svc.logins.get(start.LoginID)
	require.False(t, ok)
}

func TestMLAIOAuthCompleteLoginRejectsStateMismatchAndExpiredSession(t *testing.T) {
	exchanges := 0
	svc := NewMLAIOAuthService(nil).WithTransport(mlaiOAuthRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		exchanges++
		return mlaiJSONResponse(http.StatusOK, `{"token":"mlaid_device_new","expires":1799000000000}`), nil
	}))
	start, err := svc.StartLogin(context.Background(), nil, "lab-1", "https://code.ml.ai")
	require.NoError(t, err)
	wrongState := "https://code.ml.ai/callback?state=" + strings.Repeat("b", 32) + "&code=" + strings.Repeat("a", 60)
	_, err = svc.CompleteLogin(context.Background(), start.LoginID, wrongState, "https://code.ml.ai")
	require.Error(t, err)
	require.Contains(t, err.Error(), "MLAI_OAUTH_STATE_MISMATCH")
	require.Equal(t, 0, exchanges)
	_, ok := svc.logins.get(start.LoginID)
	require.True(t, ok)

	svc.logins.now = func() time.Time { return time.Now().Add(mlaiLoginSessionTTL + time.Minute) }
	_, err = svc.CompleteLogin(context.Background(), start.LoginID, "https://code.ml.ai/callback?state="+start.State+"&code="+strings.Repeat("a", 60), "https://code.ml.ai")
	require.Error(t, err)
	require.Contains(t, err.Error(), "MLAI_OAUTH_LOGIN_NOT_FOUND")
	require.Equal(t, 0, exchanges)
}

func TestMLAIOAuthStartLoginRejectsInvalidProxy(t *testing.T) {
	svc := NewMLAIOAuthService(nil)
	proxyID := int64(9)
	svc.proxyRepo = nil
	_, err := svc.StartLogin(context.Background(), &proxyID, "lab-1", "https://code.ml.ai")
	require.Error(t, err)
	require.Contains(t, err.Error(), "MLAI_OAUTH_PROXY_NOT_AVAILABLE")
}

type mlaiProxyRepoStub struct {
	ProxyRepository
	proxy *Proxy
}

func (r mlaiProxyRepoStub) GetByID(_ context.Context, _ int64) (*Proxy, error) {
	return r.proxy, nil
}

func TestMLAIOAuthStartLoginRejectsUnparsableProxyURL(t *testing.T) {
	svc := NewMLAIOAuthService(mlaiProxyRepoStub{proxy: &Proxy{ID: 9, Protocol: "ftp", Host: "proxy.invalid", Port: 1}})
	proxyID := int64(9)
	_, err := svc.StartLogin(context.Background(), &proxyID, "lab-1", "https://code.ml.ai")
	require.Error(t, err)
	require.Contains(t, err.Error(), "MLAI_OAUTH_PROXY_INVALID")
}

func TestMLAIClientWithProxyRejectsInvalidProxyURL(t *testing.T) {
	proxyID := int64(9)
	account := &Account{ID: 300, Platform: PlatformMLAI, ProxyID: &proxyID, Proxy: &Proxy{ID: 9, Protocol: "ftp", Host: "proxy.invalid", Port: 1}}
	client, err := account.mlaiClientWithProxy()
	require.Error(t, err)
	require.Nil(t, client)
}
