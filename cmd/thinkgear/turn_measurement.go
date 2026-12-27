package main

import "encoding/json"

type turnActivity struct {
	Retries int `json:"retry_notices"`
	Tools   int `json:"completed_tool_items"`
}

type quotaReading struct {
	Primary   *quotaWindow `json:"primary,omitempty"`
	Secondary *quotaWindow `json:"secondary,omitempty"`
}

type quotaWindow struct {
	UsedPercent *int `json:"usedPercent"`
	Minutes     int  `json:"windowDurationMins,omitempty"`
}

func (w *quotaWindow) valid() bool {
	return w != nil && w.UsedPercent != nil && *w.UsedPercent >= 0 && *w.UsedPercent <= 100 && w.Minutes >= 0
}

func (t *liveTurn) observeQuota(msg rpcMessage) bool {
	if msg.Method != "account/rateLimits/updated" || len(msg.ID) != 0 {
		return false
	}
	if t.measure {
		var event struct {
			RateLimits struct {
				LimitID string `json:"limitId"`
				quotaReading
			} `json:"rateLimits"`
		}
		if json.Unmarshal(msg.Params, &event) == nil && (event.RateLimits.LimitID == "" || event.RateLimits.LimitID == "codex") {
			if primary := event.RateLimits.Primary; primary.valid() {
				t.quota.Primary = primary
			}
			if secondary := event.RateLimits.Secondary; secondary.valid() {
				t.quota.Secondary = secondary
			}
		}
	}
	return true
}

func (t *liveTurn) observeTool(id, kind string) {
	if !t.measure || t.toolOverflow || id == "" {
		return
	}
	switch kind {
	case "commandExecution", "fileChange", "mcpToolCall", "dynamicToolCall", "collabAgentToolCall", "webSearch", "imageView", "imageGeneration":
	default:
		return
	}
	if t.toolItems == nil {
		t.toolItems = make(map[string]struct{})
	}
	if _, seen := t.toolItems[id]; seen {
		return
	}
	if len(t.toolItems) == 4096 {
		t.toolOverflow = true
		return
	}
	t.toolItems[id] = struct{}{}
}
