package service

import (
	"context"
	"errors"
	"strings"
	"time"
)

// experientialUsageProber 由 OpenAI 网关实现：它持有 cfg / 上游 HTTP 传输，能在账号
// 代理与 URL 白名单约束下调用 Experiential Labs 管理接口。
type experientialUsageProber interface {
	ProbeExperientialUsage(ctx context.Context, account *Account) (*ExperientialUsage, error)
}

// getExperientialUsage 组合被动快照与（可选）主动探测：账号列表用被动快照渲染，
// 管理端手动刷新时 forceProbe 触发一次官方接口取数并回写 account.extra。
func (s *AccountUsageService) getExperientialUsage(ctx context.Context, account *Account, forceProbe bool) (*UsageInfo, error) {
	info := &UsageInfo{Source: "passive"}

	probed := false
	var probeErr error
	if forceProbe && s.experientialUsageProber != nil && account.experientialUsageSupported() {
		usage, err := s.experientialUsageProber.ProbeExperientialUsage(ctx, account)
		probeErr = err
		if err == nil && usage != nil {
			probed = true
			updates := experientialUsageExtraUpdates(usage)
			if len(updates) > 0 {
				mergeAccountExtra(account, updates)
				if s.accountRepo != nil && account.ID > 0 {
					persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					if updateErr := s.accountRepo.UpdateExtra(persistCtx, account.ID, updates); updateErr != nil {
						cancel()
						probeErr = updateErr
					} else {
						cancel()
					}
				}
			}
		}
	}

	usage := experientialUsageFromExtra(account)
	if usage != nil {
		info.Experiential = usage
		if sampledAt, err := time.Parse(time.RFC3339, strings.TrimSpace(usage.SampledAt)); err == nil {
			info.UpdatedAt = &sampledAt
		}
	}
	if probed {
		info.Source = "active"
	}
	if probeErr != nil {
		info.Error = experientialUsageErrorMessage(probeErr)
	}

	s.addWindowStats(ctx, account, info)
	return info, nil
}

// experientialUsageErrorMessage 把探测错误翻成管理端可读文案；自定义中转的账号直接
// 说明为什么读不到官方用量，而不是抛一句 upstream 失败。
func experientialUsageErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrExperientialUsageUnsupported) {
		return err.Error()
	}
	return "experiential usage probe failed: " + err.Error()
}
