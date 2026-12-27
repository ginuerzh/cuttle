package toolaudit

import (
	"bytes"
	"encoding/json"
	"slices"
)

func (c *Collector) anthropic(data []byte) {
	var e struct {
		Type  string `json:"type"`
		Index *int   `json:"index"`
		Block struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content_block"`
		Delta struct {
			Type string  `json:"type"`
			JSON *string `json:"partial_json"`
		} `json:"delta"`
	}
	if json.Unmarshal(data, &e) != nil {
		c.interrupt("tool_input_invalid")
		return
	}
	switch e.Type {
	case "error":
		c.interrupt("tool_stream_interrupted")
		return
	case "content_block_start":
		if e.Block.Type != "tool_use" {
			return
		}
	case "content_block_delta":
		if e.Delta.Type != "input_json_delta" {
			return
		}
	case "content_block_stop":
	default:
		return
	}
	if e.Index == nil || *e.Index < 0 {
		c.interrupt("tool_stream_incomplete")
		return
	}
	k := slot{index: *e.Index}
	switch e.Type {
	case "content_block_start":
		p := c.start(k)
		if p == nil {
			return
		}
		c.appendPart(p, e.Block.ID, e.Block.Name, "")
		if c.reserve(len(e.Block.Input)) {
			p.initial = e.Block.Input
		} else {
			p.invalid = true
		}
	case "content_block_delta":
		p := c.parts[k]
		if e.Delta.JSON == nil {
			if p != nil {
				p.invalid = true
			}
			c.evidence.Gap("tool_input_invalid")
			return
		}
		c.appendPart(p, "", "", *e.Delta.JSON)
	case "content_block_stop":
		if p := c.parts[k]; p != nil {
			c.closePart(p)
		}
	}
}

func (c *Collector) chat(data []byte) {
	var e struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Index int `json:"index"`
			Delta struct {
				Tools []struct {
					Index    *int   `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name string `json:"name"`
						Args string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &e) != nil {
		c.interrupt("tool_input_invalid")
		return
	}
	if len(e.Error) > 0 && string(e.Error) != "null" {
		c.interrupt("tool_stream_interrupted")
		return
	}
	for _, choice := range e.Choices {
		for _, tc := range choice.Delta.Tools {
			if choice.Index < 0 || tc.Index == nil || *tc.Index < 0 {
				c.interrupt("tool_stream_incomplete")
				continue
			}
			k := slot{choice.Index, *tc.Index}
			p := c.parts[k]
			if p == nil {
				p = c.start(k)
			}
			if p != nil {
				c.appendPart(p, tc.ID, tc.Function.Name, tc.Function.Args)
			}
		}
		if choice.Finish == "" {
			continue
		}
		var keys []slot
		for k := range c.parts {
			if k.choice == choice.Index {
				keys = append(keys, k)
			}
		}
		slices.SortFunc(keys, func(a, b slot) int { return a.index - b.index })
		for _, k := range keys {
			p := c.parts[k]
			if p.closed {
				continue
			}
			if choice.Finish != "tool_calls" {
				p.invalid = true
				c.evidence.Gap("tool_stream_incomplete")
			}
			c.closePart(p)
		}
		if len(keys) == 0 && choice.Finish == "tool_calls" {
			c.evidence.Gap("tool_stream_incomplete")
		}
	}
}

func (c *Collector) responseEvent(data []byte) {
	var e struct {
		Type     string          `json:"type"`
		Response json.RawMessage `json:"response"`
		Index    *int            `json:"output_index"`
		Item     struct {
			Type string `json:"type"`
		} `json:"item"`
	}
	if json.Unmarshal(data, &e) != nil {
		c.evidence.Gap("tool_input_invalid")
		return
	}
	switch e.Type {
	case "response.output_item.added", "response.output_item.done":
		if e.Item.Type != "function_call" && e.Item.Type != "custom_tool_call" {
			return
		}
		fallthrough
	case "response.function_call_arguments.delta", "response.function_call_arguments.done", "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
		// Track indices only. An item omitted from an otherwise valid terminal
		// event must leave a gap even if another item completed.
		if e.Index == nil || *e.Index < 0 {
			c.evidence.Gap("tool_stream_incomplete")
			return
		}
		if c.pendingOutputs == nil {
			c.pendingOutputs = make(map[int]struct{})
		}
		if _, ok := c.pendingOutputs[*e.Index]; !ok && len(c.pendingOutputs) >= MaxCallsPerRequest {
			c.evidence.Gap("tool_assembly_limit")
			return
		}
		c.pendingOutputs[*e.Index] = struct{}{}
	case "response.completed", "response.incomplete", "response.failed":
		c.terminal = true
		c.output(e.Response)
	case "error":
		c.evidence.Gap("tool_stream_interrupted")
	}
}

func (c *Collector) output(body []byte) {
	var r struct {
		Output []responsesItem `json:"output"`
	}
	if json.Unmarshal(body, &r) != nil || bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		c.evidence.Gap("tool_input_invalid")
		return
	}
	if c.responses && r.Output == nil {
		c.evidence.Gap("tool_stream_incomplete")
	}
	for i, item := range r.Output {
		if item.Type != "function_call" && item.Type != "custom_tool_call" {
			continue
		}
		delete(c.pendingOutputs, i)
		if item.Status != "" && item.Status != "completed" {
			c.evidence.Gap("tool_stream_incomplete")
			continue
		}
		call := item.call()
		if item.Type == "custom_tool_call" && (len(item.Input) == 0 || string(item.Input) == "null") && item.Arguments == "" {
			c.evidence.Gap("tool_input_invalid")
			continue
		}
		c.add(call, item.Type == "function_call")
	}
}
