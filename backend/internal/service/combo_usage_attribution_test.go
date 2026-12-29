//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGatewayServiceRecordUsage_ComboAliasAttributionBillsTargetModel(t *testing.T) {
	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	svc := newGatewayRecordUsageServiceForTest(usageRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
	svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"claude-sonnet-4-5": {InputCostPerToken: 3e-6, OutputCostPerToken: 15e-6},
	}})
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	group := &Group{ID: 31, Platform: PlatformAnthropic, RateMultiplier: 1}

	err := svc.RecordUsage(context.Background(), &RecordUsageInput{
		Result: &ForwardResult{
			RequestID:     "combo_alias_attribution",
			Model:         "claude-sonnet-4-5",
			UpstreamModel: "claude-sonnet-4-5",
			Usage:         ClaudeUsage{InputTokens: 1000, OutputTokens: 100},
			Duration:      time.Second,
		},
		APIKey:  &APIKey{ID: 501, GroupID: &group.ID, Group: group},
		User:    &User{ID: 601},
		Account: &Account{ID: 701, Platform: PlatformAnthropic, Type: AccountTypeAPIKey},
		ChannelUsageFields: ChannelUsageFields{
			OriginalModel:      "claude-sonnet-4-5",
			ChannelMappedModel: "claude-sonnet-4-5",
			ComboAlias:         "asisten-kerja",
		},
	})

	require.NoError(t, err)
	require.NotNil(t, usageRepo.lastLog)
	require.Equal(t, "asisten-kerja", usageRepo.lastLog.RequestedModel)
	require.Equal(t, "claude-sonnet-4-5", usageRepo.lastLog.Model)
	require.InDelta(t, 1000*3e-6+100*15e-6, usageRepo.lastLog.TotalCost, 1e-12)
}

func TestOpenAIGatewayServiceRecordUsage_ComboAliasAttributionBillsTargetModel(t *testing.T) {
	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	svc := newOpenAIRecordUsageServiceForTest(usageRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	svc.billingService = NewBillingService(svc.cfg, &PricingService{pricingData: map[string]*LiteLLMModelPricing{
		"gpt-5.5": {InputCostPerToken: 2e-6, OutputCostPerToken: 8e-6},
	}})
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	group := &Group{ID: 32, Platform: PlatformOpenAI, RateMultiplier: 1}

	require.NoError(t, svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{
			RequestID:     "combo_alias_attribution_openai",
			Model:         "gpt-5.5",
			UpstreamModel: "gpt-5.5",
			Usage: OpenAIUsage{
				InputTokens:  1000,
				OutputTokens: 100,
			},
			Duration: time.Second,
		},
		APIKey:  &APIKey{ID: 501, GroupID: &group.ID, Group: group},
		User:    &User{ID: 601},
		Account: &Account{ID: 702, Platform: PlatformOpenAI, Type: AccountTypeAPIKey},
		ChannelUsageFields: ChannelUsageFields{
			OriginalModel:      "gpt-5.5",
			ChannelMappedModel: "gpt-5.5",
			ComboAlias:         "asisten-kerja",
		},
	}))
	require.NotNil(t, usageRepo.lastLog)
	require.Equal(t, "asisten-kerja", usageRepo.lastLog.RequestedModel)
	require.Equal(t, "gpt-5.5", usageRepo.lastLog.Model)
	require.InDelta(t, 1000*2e-6+100*8e-6, usageRepo.lastLog.TotalCost, 1e-12)
}
