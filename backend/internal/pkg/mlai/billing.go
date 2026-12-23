package mlai

import (
	"context"

	"github.com/tidwall/gjson"
)

const billingPath = "/api/billing"

type Billing struct {
	Configured         bool           `json:"configured"`
	Plan               string         `json:"plan"`
	Status             string         `json:"status"`
	Paid               bool           `json:"paid"`
	Unlimited          bool           `json:"unlimited"`
	Access             string         `json:"access"`
	Builders           int            `json:"builders"`
	Runs               int            `json:"runs"`
	PeriodStart        string         `json:"periodStart"`
	PeriodEnd          string         `json:"periodEnd"`
	CancelAtPeriodEnd  bool           `json:"cancelAtPeriodEnd"`
	DailyLimits        BillingLimits  `json:"dailyLimits"`
	Trial              BillingTrial   `json:"trial"`
	Credits            BillingCredits `json:"credits"`
	SubscriptionActive bool           `json:"-"`
	Raw                gjson.Result   `json:"-"`
}

type BillingLimits struct {
	RunStart        int `json:"run_start"`
	WorkspaceCreate int `json:"workspace_create"`
}

type BillingTrial struct {
	Active        bool   `json:"active"`
	EndsAt        string `json:"endsAt"`
	FrontierToken int64  `json:"frontierTokens"`
	FrontierUsed  int64  `json:"frontierUsed"`
}

type BillingCredits struct {
	Plan      string          `json:"plan"`
	Account   string          `json:"account"`
	Payer     bool            `json:"payer"`
	Builders  int             `json:"builders"`
	Allowance *int64          `json:"allowance"`
	Used      int64           `json:"used"`
	Monthly   *int64          `json:"monthlyLeft"`
	Bank      int64           `json:"bank"`
	Available *int64          `json:"available"`
	Running   int             `json:"running"`
	CPU       BillingCPU      `json:"cpu"`
	Reviews   BillingReviews  `json:"reviews"`
	Frontier  BillingFrontier `json:"frontier"`
	PeriodEnd string          `json:"periodEnd"`
}

type BillingCPU struct {
	Allowance int64  `json:"allowance"`
	Used      int64  `json:"used"`
	Pack      int64  `json:"pack"`
	Left      *int64 `json:"left"`
}

type BillingReviews struct {
	Allowance int64  `json:"allowance"`
	Used      int64  `json:"used"`
	Pack      int64  `json:"pack"`
	Left      *int64 `json:"left"`
}

type BillingFrontier struct {
	Balance int64   `json:"balance"`
	Spent   int64   `json:"spent"`
	Fee     float64 `json:"fee"`
}

func (c *Client) FetchBilling(ctx context.Context, deviceToken string) (*Billing, error) {
	result, err := c.do(ctx, billingPath, requestOptions{
		method:        "GET",
		token:         deviceToken,
		authenticated: true,
	})
	if err != nil {
		return nil, err
	}
	billing := &Billing{
		Configured:        result.Get("configured").Bool(),
		Plan:              result.Get("plan").String(),
		Status:            result.Get("status").String(),
		Paid:              result.Get("paid").Bool(),
		Unlimited:         result.Get("unlimited").Bool(),
		Access:            result.Get("access").String(),
		Builders:          int(result.Get("builders").Int()),
		Runs:              int(result.Get("runs").Int()),
		PeriodStart:       result.Get("periodStart").String(),
		PeriodEnd:         result.Get("periodEnd").String(),
		CancelAtPeriodEnd: result.Get("cancelAtPeriodEnd").Bool(),
		DailyLimits: BillingLimits{
			RunStart:        int(result.Get("dailyLimits.run_start").Int()),
			WorkspaceCreate: int(result.Get("dailyLimits.workspace_create").Int()),
		},
		Trial: BillingTrial{
			Active:        result.Get("trial.active").Bool(),
			EndsAt:        result.Get("trial.endsAt").String(),
			FrontierToken: result.Get("trial.frontierTokens").Int(),
			FrontierUsed:  result.Get("trial.frontierUsed").Int(),
		},
		Credits: BillingCredits{
			Plan:      result.Get("credits.plan").String(),
			Account:   result.Get("credits.account").String(),
			Payer:     result.Get("credits.payer").Bool(),
			Builders:  int(result.Get("credits.builders").Int()),
			Allowance: nullableInt64(result.Get("credits.allowance")),
			Used:      result.Get("credits.used").Int(),
			Monthly:   nullableInt64(result.Get("credits.monthlyLeft")),
			Bank:      result.Get("credits.bank").Int(),
			Available: nullableInt64(result.Get("credits.available")),
			Running:   int(result.Get("credits.running").Int()),
			CPU: BillingCPU{
				Allowance: result.Get("credits.cpu.allowance").Int(),
				Used:      result.Get("credits.cpu.used").Int(),
				Pack:      result.Get("credits.cpu.pack").Int(),
				Left:      nullableInt64(result.Get("credits.cpu.left")),
			},
			Reviews: BillingReviews{
				Allowance: result.Get("credits.reviews.allowance").Int(),
				Used:      result.Get("credits.reviews.used").Int(),
				Pack:      result.Get("credits.reviews.pack").Int(),
				Left:      nullableInt64(result.Get("credits.reviews.left")),
			},
			Frontier: BillingFrontier{
				Balance: result.Get("credits.frontier.balance").Int(),
				Spent:   result.Get("credits.frontier.spent").Int(),
				Fee:     result.Get("credits.frontier.fee").Float(),
			},
			PeriodEnd: result.Get("credits.periodEnd").String(),
		},
		Raw: result,
	}
	billing.SubscriptionActive = billing.Configured && (billing.Status != "" || billing.Plan != "")
	return billing, nil
}

func nullableInt64(value gjson.Result) *int64 {
	if !value.Exists() || value.Type == gjson.Null {
		return nil
	}
	parsed := value.Int()
	return &parsed
}
