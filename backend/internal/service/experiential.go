package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// Experiential Labs（https://docs.experientiallabs.ai）作为多协议 API Key 供应商接入：
// 推理面是 OpenAI Chat Completions / Responses 与 Anthropic Messages 三种原生端点，
// 管理面是一组只读的 /api 接口，用同一把 "xpl_" 组织密钥鉴权：
//
//	GET /api/whoami                              -> {org_id, key_id, key_name, is_provisioning}
//	GET /api/v1/credits                          -> {data:{total_credits, total_usage, plan}}
//	GET /api/v1/key                              -> {data:{label, usage, limit, limit_remaining,
//	                                                 limit_reset, usage_daily, usage_weekly,
//	                                                 usage_monthly, is_free_tier}}
//	GET /api/gateway/keys/{api_key_id}/limits    -> spend cap (nano-USD) + request/token windows
//
// 金额单位为美元；credit 余额 = total_credits - total_usage。限流窗口是组织/密钥级快照，
// 不参与调度阈值停调（额度耗尽由上游 402/429 驱动既有冷却）。

const (
	// DefaultExperientialTestModel 是连接测试未指定模型时的默认模型。上游模型清单
	// 是权威来源（测试模型下拉框按 /v1/models 列出），这里只是兜底。
	DefaultExperientialTestModel = "gpt-6-luna"

	experientialUsageSnapshotExtraKey = "experiential_usage_snapshot"
	experientialUsageSampledAtKey     = "experiential_usage_sampled_at"
	experientialUsageProbeTimeout     = 15 * time.Second
	experientialUsageMaxBodyBytes     = 256 * 1024
	experientialUsageCacheTTL         = 60 * time.Second
)

// ErrExperientialUsageUnsupported 表示账号不是官方主机的 API Key 账号：自定义中转的密钥
// 不发给官方管理接口（与 Command Code / Cline 同一约定）。
var ErrExperientialUsageUnsupported = infraerrors.BadRequest(
	"EXPERIENTIAL_USAGE_UNSUPPORTED",
	"usage, credits and limits can only be read for an Experiential Labs API key account on api.experientiallabs.ai",
)

// IsExperiential 报告平台是否为 Experiential Labs。
func (a *Account) IsExperiential() bool {
	return a != nil && a.Platform == PlatformExperiential
}

// experientialUsageSupported 报告账号能否查询用量：Experiential Labs 的 API Key 账号。
// 探测发往账号自己的 base_url origin（与推理同一主机、同一把密钥），因此自定义中转
// 也能读它自己的 /api 接口；主机不属于该实现时由上游返回 404，错误原样呈现。
func (a *Account) experientialUsageSupported() bool {
	return a != nil && a.IsExperiential() && a.Type == AccountTypeAPIKey
}

// experientialAPIOrigin 把推理 base（.../v1 或裸 origin）规约为管理接口的 origin。
func experientialAPIOrigin(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	trimmed = strings.TrimSuffix(trimmed, "/v1")
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "https://api.experientiallabs.ai"
	}
	return parsed.Scheme + "://" + parsed.Host
}

// ExperientialPlanWindow 是计划内模型或组织共享的 token 窗口。
type ExperientialPlanWindow struct {
	Window          string `json:"window"`
	UsedTokens      int64  `json:"used_tokens"`
	LimitTokens     int64  `json:"limit_tokens"`
	RemainingTokens int64  `json:"remaining_tokens"`
	ResetsAt        string `json:"resets_at,omitempty"`
}

// ExperientialRateLimits 是密钥的请求 / token 速率窗口（整数，null 表示不限制）。
type ExperientialRateLimits struct {
	SpendCapUSD       *float64 `json:"spend_cap_usd,omitempty"`
	SpendCapPeriod    string   `json:"spend_cap_period,omitempty"`
	RequestsPerMinute *int64   `json:"requests_per_minute,omitempty"`
	TokensPerMinute   *int64   `json:"tokens_per_minute,omitempty"`
	TokensPerHour     *int64   `json:"tokens_per_hour,omitempty"`
	TokensPerDay      *int64   `json:"tokens_per_day,omitempty"`
	Tier              string   `json:"tier,omitempty"`
	Source            string   `json:"source,omitempty"`
}

// ExperientialUsage 是一次官方用量探测的汇总快照，既下发到管理端 UI，也持久化到
// account.extra 供账号列表直接展示。
type ExperientialUsage struct {
	// 组织信用额度（来自 /api/v1/credits）。
	TotalCredits float64 `json:"total_credits"`
	TotalUsage   float64 `json:"total_usage"`
	Balance      float64 `json:"balance"`
	PlanTier     string  `json:"plan_tier,omitempty"`
	// 当前密钥（来自 /api/v1/key）。
	KeyLabel          string   `json:"key_label,omitempty"`
	KeyUsage          float64  `json:"key_usage"`
	KeyLimit          *float64 `json:"key_limit,omitempty"`
	KeyLimitRemaining *float64 `json:"key_limit_remaining,omitempty"`
	KeyLimitReset     string   `json:"key_limit_reset,omitempty"`
	UsageDaily        float64  `json:"usage_daily"`
	UsageWeekly       float64  `json:"usage_weekly"`
	UsageMonthly      float64  `json:"usage_monthly"`
	IsFreeTier        bool     `json:"is_free_tier,omitempty"`
	// 密钥速率窗口与组织共享的 token 窗口。
	RateLimits *ExperientialRateLimits  `json:"rate_limits,omitempty"`
	Windows    []ExperientialPlanWindow `json:"windows,omitempty"`
	OrgID      string                   `json:"org_id,omitempty"`
	KeyID      string                   `json:"key_id,omitempty"`
	SampledAt  string                   `json:"sampled_at,omitempty"`
}

type experientialWhoami struct {
	OrgID    string `json:"org_id"`
	OrgSlug  string `json:"org_slug"`
	KeyID    string `json:"key_id"`
	KeyName  string `json:"key_name"`
	Identity string `json:"identity_id"`
}

type experientialCreditsData struct {
	TotalCredits *float64 `json:"total_credits"`
	TotalUsage   *float64 `json:"total_usage"`
	Plan         *struct {
		Tier    string `json:"tier"`
		OrgWide []struct {
			Window          string `json:"window"`
			UsedTokens      int64  `json:"used_tokens"`
			LimitTokens     int64  `json:"limit_tokens"`
			RemainingTokens int64  `json:"remaining_tokens"`
			ResetsAt        string `json:"resets_at"`
		} `json:"org_wide"`
	} `json:"plan"`
}

type experientialKeyData struct {
	Label          string   `json:"label"`
	Usage          *float64 `json:"usage"`
	Limit          *float64 `json:"limit"`
	LimitRemaining *float64 `json:"limit_remaining"`
	LimitReset     string   `json:"limit_reset"`
	IsFreeTier     bool     `json:"is_free_tier"`
	UsageDaily     *float64 `json:"usage_daily"`
	UsageWeekly    *float64 `json:"usage_weekly"`
	UsageMonthly   *float64 `json:"usage_monthly"`
}

type experientialLimitsData struct {
	APINanoSpendCap *int64 `json:"daily_spend_cap_nano_usd"`
	SpendCapPeriod  string `json:"spend_cap_period"`
	RequestsPerMin  *int64 `json:"requests_per_minute"`
	TokensPerMin    *int64 `json:"tokens_per_minute"`
	TokensPerHour   *int64 `json:"tokens_per_hour"`
	TokensPerDay    *int64 `json:"tokens_per_day"`
	Tier            string `json:"tier"`
	Source          string `json:"source"`
}

// ProbeExperientialUsage 拉取组织信用额度、当前密钥用量与速率窗口。
// 任何一步失败都返回 nil, err；调用方据此把错误文案带给管理端。
func (s *OpenAIGatewayService) ProbeExperientialUsage(ctx context.Context, account *Account) (*ExperientialUsage, error) {
	if s == nil || account == nil {
		return nil, ErrExperientialUsageUnsupported
	}
	if !account.experientialUsageSupported() {
		return nil, ErrExperientialUsageUnsupported
	}
	apiKey := strings.TrimSpace(account.GetCNAPIKey())
	if apiKey == "" {
		apiKey = strings.TrimSpace(account.GetCredential("api_key"))
	}
	if apiKey == "" {
		return nil, ErrExperientialUsageUnsupported
	}
	origin := experientialAPIOrigin(account.GetCredential("base_url"))
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}

	usage := &ExperientialUsage{}
	whoami, err := experientialGet[experientialWhoami](s, ctx, account, origin, apiKey, proxyURL, "/api/whoami")
	if err != nil {
		return nil, err
	}
	if whoami != nil {
		usage.OrgID = strings.TrimSpace(whoami.OrgID)
		usage.KeyID = strings.TrimSpace(whoami.KeyID)
		if usage.KeyLabel == "" {
			usage.KeyLabel = strings.TrimSpace(whoami.KeyName)
		}
	}

	credits, err := experientialGet[struct {
		Data experientialCreditsData `json:"data"`
	}](s, ctx, account, origin, apiKey, proxyURL, "/api/v1/credits")
	if err != nil {
		return nil, err
	}
	if credits != nil {
		data := credits.Data
		if data.TotalCredits != nil {
			usage.TotalCredits = *data.TotalCredits
		}
		if data.TotalUsage != nil {
			usage.TotalUsage = *data.TotalUsage
		}
		usage.Balance = usage.TotalCredits - usage.TotalUsage
		if data.Plan != nil {
			usage.PlanTier = strings.TrimSpace(data.Plan.Tier)
			for _, window := range data.Plan.OrgWide {
				usage.Windows = append(usage.Windows, ExperientialPlanWindow{
					Window:          strings.TrimSpace(window.Window),
					UsedTokens:      window.UsedTokens,
					LimitTokens:     window.LimitTokens,
					RemainingTokens: window.RemainingTokens,
					ResetsAt:        strings.TrimSpace(window.ResetsAt),
				})
			}
		}
	}

	keyInfo, err := experientialGet[struct {
		Data experientialKeyData `json:"data"`
	}](s, ctx, account, origin, apiKey, proxyURL, "/api/v1/key")
	if err != nil {
		return nil, err
	}
	if keyInfo != nil {
		data := keyInfo.Data
		usage.KeyLabel = strings.TrimSpace(data.Label)
		if data.Usage != nil {
			usage.KeyUsage = *data.Usage
		}
		usage.KeyLimit = data.Limit
		usage.KeyLimitRemaining = data.LimitRemaining
		usage.KeyLimitReset = strings.TrimSpace(data.LimitReset)
		usage.IsFreeTier = data.IsFreeTier
		if data.UsageDaily != nil {
			usage.UsageDaily = *data.UsageDaily
		}
		if data.UsageWeekly != nil {
			usage.UsageWeekly = *data.UsageWeekly
		}
		if data.UsageMonthly != nil {
			usage.UsageMonthly = *data.UsageMonthly
		}
	}

	if usage.KeyID != "" {
		limitsPath := "/api/gateway/keys/" + url.PathEscape(usage.KeyID) + "/limits"
		limits, limitsErr := experientialGet[experientialLimitsData](s, ctx, account, origin, apiKey, proxyURL, limitsPath)
		if limitsErr != nil {
			// 速率窗口是可选信息：取不到不影响余额与信用额度展示。
			logger.LegacyPrintf("service.experiential_usage", "[experiential] limits probe failed: account=%d error=%v", account.ID, limitsErr)
		} else if limits != nil {
			window := &ExperientialRateLimits{
				SpendCapPeriod:    strings.TrimSpace(limits.SpendCapPeriod),
				RequestsPerMinute: limits.RequestsPerMin,
				TokensPerMinute:   limits.TokensPerMin,
				TokensPerHour:     limits.TokensPerHour,
				TokensPerDay:      limits.TokensPerDay,
				Tier:              strings.TrimSpace(limits.Tier),
				Source:            strings.TrimSpace(limits.Source),
			}
			if limits.APINanoSpendCap != nil {
				capUSD := float64(*limits.APINanoSpendCap) / 1_000_000_000
				window.SpendCapUSD = &capUSD
			}
			usage.RateLimits = window
		}
	}

	usage.SampledAt = time.Now().UTC().Format(time.RFC3339)
	return usage, nil
}

// experientialGet 发一次带 Bearer 的 GET 并按 JSON 解码；非 2xx 转成可读错误。
func experientialGet[T any](s *OpenAIGatewayService, ctx context.Context, account *Account, origin, apiKey, proxyURL, path string) (*T, error) {
	target := origin + path
	if s.cfg != nil && s.cfg.Security.URLAllowlist.Enabled {
		validated, err := cnValidateProbeURL(s.cfg, target)
		if err != nil {
			return nil, infraerrors.New(http.StatusForbidden, "EXPERIENTIAL_USAGE_URL_REJECTED", err.Error())
		}
		target = validated
	}
	callCtx, cancel := context.WithTimeout(ctx, experientialUsageProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, target, nil)
	if err != nil {
		return nil, infraerrors.Newf(http.StatusInternalServerError, "EXPERIENTIAL_USAGE_REQUEST_FAILED", "build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	if account != nil {
		account.ApplyHeaderOverrides(req.Context(), req.Header)
	}
	resp, err := s.doOpenAIUpstream(req, proxyURL, account)
	if err != nil {
		return nil, fmt.Errorf("upstream request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, experientialUsageMaxBodyBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(strings.TrimSpace(string(body)), 200))
	}
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("invalid JSON from %s: %w", path, err)
	}
	return &out, nil
}

// experientialUsageExtraUpdates 把快照写进 account.extra，供账号列表被动展示。
func experientialUsageExtraUpdates(usage *ExperientialUsage) map[string]any {
	if usage == nil {
		return nil
	}
	payload, err := json.Marshal(usage)
	if err != nil {
		return nil
	}
	return map[string]any{
		experientialUsageSnapshotExtraKey: json.RawMessage(payload),
		experientialUsageSampledAtKey:     usage.SampledAt,
	}
}

// experientialUsageFromExtra 读取持久化快照；没有快照时返回 nil。
func experientialUsageFromExtra(account *Account) *ExperientialUsage {
	if account == nil || account.Extra == nil {
		return nil
	}
	raw, ok := account.Extra[experientialUsageSnapshotExtraKey]
	if !ok || raw == nil {
		return nil
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var usage ExperientialUsage
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil
	}
	return &usage
}
