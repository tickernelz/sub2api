package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/mlai"
	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
)

const (
	mlaiLoginSessionTTL     = 15 * time.Minute
	mlaiLoginSessionMaxKeep = 1024
)

type MLOAuthSession struct {
	State     string
	Verifier  string
	Challenge string
	Label     string
	ProxyURL  string
	Port      int
	ExpiresAt time.Time
	Session   *mlai.Session
}

type MLOAuthStart struct {
	LoginID      string `json:"login_id"`
	AuthorizeURL string `json:"authorize_url"`
	State        string `json:"state"`
	ExpiresIn    int    `json:"expires_in"`
}

type MLOAuthResult struct {
	Session *mlai.Session
	Email   string
	Name    string
}

type mlaiLoginStore struct {
	mu       sync.Mutex
	sessions map[string]*MLOAuthSession
	now      func() time.Time
}

func newMLAILoginStore() *mlaiLoginStore {
	return &mlaiLoginStore{sessions: make(map[string]*MLOAuthSession), now: time.Now}
}

func (s *mlaiLoginStore) set(id string, session *MLOAuthSession) {
	if s == nil || session == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.sessions[id]; !exists && len(s.sessions) >= mlaiLoginSessionMaxKeep {
		s.pruneLocked(s.now())
	}
	s.sessions[id] = session
}

func (s *mlaiLoginStore) get(id string) (*MLOAuthSession, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[id]
	if !ok {
		return nil, false
	}
	if s.now().After(session.ExpiresAt) {
		delete(s.sessions, id)
		return nil, false
	}
	return session, true
}

func (s *mlaiLoginStore) delete(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, id)
}

func (s *mlaiLoginStore) pruneLocked(now time.Time) {
	for id, session := range s.sessions {
		if session == nil || now.After(session.ExpiresAt) {
			delete(s.sessions, id)
		}
	}
}

type MLAIOAuthService struct {
	logins     *mlaiLoginStore
	proxyRepo  ProxyRepository
	httpClient mlai.Doer
	now        func() time.Time
}

func NewMLAIOAuthService(proxyRepo ProxyRepository) *MLAIOAuthService {
	logins := newMLAILoginStore()
	return &MLAIOAuthService{
		logins:     logins,
		proxyRepo:  proxyRepo,
		httpClient: &http.Client{Timeout: 45 * time.Second},
		now:        logins.now,
	}
}

func (s *MLAIOAuthService) WithTransport(doer mlai.Doer) *MLAIOAuthService {
	if s != nil && doer != nil {
		s.httpClient = doer
	}
	return s
}

func (s *MLAIOAuthService) StartLogin(ctx context.Context, proxyID *int64, label, baseURL string) (*MLOAuthStart, error) {
	if s == nil {
		return nil, infraerrors.New(http.StatusServiceUnavailable, "MLAI_OAUTH_NOT_AVAILABLE", "mlai oauth service is not available")
	}
	proxyURL, err := s.proxyURL(ctx, proxyID)
	if err != nil {
		return nil, err
	}
	client, err := s.clientFor(baseURL, proxyURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(label) == "" {
		label = mlaiLoginDefaultLabel()
	}
	pending, err := mlai.NewPendingLogin(label, mlaiLoginSessionTTL)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusInternalServerError, "MLAI_OAUTH_START_FAILED", "%v", err)
	}
	loginID := mlai.NewLoginID()
	port, portErr := mlaiReserveCallbackPort()
	if portErr != nil {
		return nil, infraerrors.Newf(http.StatusInternalServerError, "MLAI_OAUTH_START_FAILED", "%v", portErr)
	}
	s.logins.set(loginID, &MLOAuthSession{
		State:     pending.State,
		Verifier:  pending.Verifier,
		Challenge: pending.Challenge,
		Label:     pending.Label,
		ProxyURL:  proxyURL,
		Port:      port,
		ExpiresAt: s.now().Add(mlaiLoginSessionTTL),
	})
	return &MLOAuthStart{
		LoginID:      loginID,
		AuthorizeURL: client.AuthorizeURL(pending.State, pending.Challenge, pending.Label, strconv.Itoa(port)),
		State:        pending.State,
		ExpiresIn:    int(mlaiLoginSessionTTL / time.Second),
	}, nil
}

func mlaiLoginDefaultLabel() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "sub2api"
	}
	host = strings.TrimSuffix(host, ".local")
	host = strings.TrimSpace(host)
	if host == "" {
		return "sub2api"
	}
	if len(host) > 60 {
		host = host[:60]
	}
	return host
}

func mlaiReserveCallbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return 0, errors.New("loopback listener has no tcp address")
	}
	port := addr.Port
	if err := listener.Close(); err != nil {
		return 0, err
	}
	return port, nil
}

func (s *MLAIOAuthService) CompleteLogin(ctx context.Context, loginID, callbackInput, baseURL string) (*MLOAuthResult, error) {
	if s == nil {
		return nil, infraerrors.New(http.StatusServiceUnavailable, "MLAI_OAUTH_NOT_AVAILABLE", "mlai oauth service is not available")
	}
	loginID = strings.TrimSpace(loginID)
	if loginID == "" {
		return nil, infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_LOGIN_REQUIRED", "login_id is required")
	}
	pending, ok := s.logins.get(loginID)
	if !ok {
		return nil, infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_LOGIN_NOT_FOUND", "login session not found or expired")
	}
	code, state := mlai.ParseCallbackCode(callbackInput)
	if code == "" {
		return nil, infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_CODE_REQUIRED", "the callback url or code is required")
	}
	if !mlai.ValidateState(pending.State, state) {
		return nil, infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_STATE_MISMATCH", "the callback state does not match this login")
	}
	if len(code) < mlai.MinAuthCodeLen {
		return nil, infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_CODE_INVALID", "the authorization code looks incomplete")
	}
	client, err := s.clientFor(baseURL, pending.ProxyURL)
	if err != nil {
		return nil, err
	}
	session, err := client.ExchangeCode(ctx, code, pending.Verifier)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusBadGateway, "MLAI_OAUTH_EXCHANGE_FAILED", "%v", err)
	}
	s.logins.delete(loginID)
	result := &MLOAuthResult{Session: session, Name: session.Label}
	if whoami, whoErr := client.Whoami(ctx, session.Token); whoErr == nil {
		result.Email = strings.TrimSpace(whoami.Get("email").String())
		if name := strings.TrimSpace(whoami.Get("name").String()); name != "" {
			result.Name = name
		}
	}
	return result, nil
}

func (s *MLAIOAuthService) BuildCredentials(result *MLOAuthResult, baseURL string) map[string]any {
	credentials := map[string]any{
		"base_url":  firstNonEmptyMLAI(strings.TrimSpace(baseURL), DefaultMLAIBaseURL),
		"auth_kind": MLAIAuthKindOAuth,
	}
	if result == nil || result.Session == nil {
		return credentials
	}
	credentials["access_token"] = result.Session.Token
	if result.Session.DeviceID != "" {
		credentials["device_id"] = result.Session.DeviceID
	}
	if result.Session.Label != "" {
		credentials["label"] = result.Session.Label
	}
	if result.Session.Expires > 0 {
		credentials["expires_at"] = result.Session.Expires
	}
	if result.Email != "" {
		credentials["email"] = result.Email
	}
	if result.Name != "" {
		credentials["name"] = result.Name
	}
	credentials["last_refresh"] = time.Now().UTC().Format(time.RFC3339)
	return credentials
}

func (s *MLAIOAuthService) clientFor(baseURL, proxyURL string) (*mlai.Client, error) {
	base := firstNonEmptyMLAI(baseURL, DefaultMLAIBaseURL)
	var doer = s.httpClient
	_, parsed, err := proxyurl.Parse(proxyURL)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusBadRequest, "MLAI_OAUTH_PROXY_INVALID", "%v", err)
	}
	if parsed != nil {
		doer = &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(parsed)}}
	}
	return mlai.NewClient(doer).WithBaseURL(base), nil
}

func (s *MLAIOAuthService) proxyURL(ctx context.Context, proxyID *int64) (string, error) {
	if proxyID == nil {
		return "", nil
	}
	if s.proxyRepo == nil {
		return "", infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_PROXY_NOT_AVAILABLE", "proxy repository is not available")
	}
	proxy, err := s.proxyRepo.GetByID(ctx, *proxyID)
	if err != nil {
		if errors.Is(err, ErrProxyNotFound) {
			return "", infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_PROXY_NOT_FOUND", "configured proxy was not found")
		}
		return "", infraerrors.New(http.StatusServiceUnavailable, "MLAI_OAUTH_PROXY_LOOKUP_FAILED", "proxy lookup is temporarily unavailable")
	}
	if proxy == nil {
		return "", infraerrors.New(http.StatusBadRequest, "MLAI_OAUTH_PROXY_NOT_FOUND", "configured proxy was not found")
	}
	return proxy.URL(), nil
}
