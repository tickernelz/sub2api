package mlai

import (
	"context"

	"github.com/tidwall/gjson"
)

type Capabilities struct {
	Protocol        int      `json:"protocol"`
	MinimumProtocol int      `json:"minimumProtocol"`
	Execution       []string `json:"execution"`
	Capabilities    []string `json:"capabilities"`
	Disabled        []string `json:"disabled"`
	DefaultModel    string   `json:"defaultModel"`
	Models          []Model  `json:"models"`
}

type Model struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Available   bool     `json:"available"`
	Vision      bool     `json:"vision"`
	Frontier    bool     `json:"frontier"`
	CreditLabel string   `json:"creditLabel"`
	Efforts     []string `json:"efforts"`
}

func (c *Client) FetchCapabilities(ctx context.Context) (*Capabilities, error) {
	result, err := c.do(ctx, clientsPath, requestOptions{method: "GET"})
	if err != nil {
		return nil, err
	}
	caps := &Capabilities{
		Protocol:        int(result.Get("protocol").Int()),
		MinimumProtocol: int(result.Get("minimumProtocol").Int()),
		Execution:       stringSlice(result.Get("execution")),
		Capabilities:    stringSlice(result.Get("capabilities")),
		Disabled:        stringSlice(result.Get("disabled")),
		DefaultModel:    result.Get("defaultModel").String(),
	}
	for _, model := range result.Get("models").Array() {
		caps.Models = append(caps.Models, Model{
			ID:          model.Get("id").String(),
			Label:       model.Get("label").String(),
			Available:   model.Get("available").Bool(),
			Vision:      model.Get("vision").Bool(),
			Frontier:    model.Get("frontier").Bool(),
			CreditLabel: model.Get("creditLabel").String(),
			Efforts:     stringSlice(model.Get("efforts")),
		})
	}
	return caps, nil
}

func stringSlice(value gjson.Result) []string {
	if !value.IsArray() {
		return nil
	}
	items := value.Array()
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.String())
	}
	return out
}
