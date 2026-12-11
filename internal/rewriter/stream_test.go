package rewriter

import "testing"

func TestExtractStreamState(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantReason string
		wantDone   bool
	}{
		{"done sentinel", `data: [DONE]`, "", true},
		{"anthropic message delta", `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`, "tool_calls", false},
		{"anthropic top-level", `{"stop_reason":"end_turn"}`, "stop", false},
		{"openai choice", `data: {"choices":[{"finish_reason":"length"}]}`, "length", false},
		{"openai null first choice", `{"choices":[{"finish_reason":null},{"finish_reason":"stop"}]}`, "stop", false},
		{"responses api", `{"response":{"stop_reason":"max_output_tokens"}}`, "length", false},
		{"ordinary event", `data: {"choices":[{"delta":{"content":"hi"}}]}`, "", false},
		{"not json", `data: hello`, "", false},

		// Anthropic and the Responses API frame every event with an `event:`
		// line, so the old first-byte check dropped the whole frame and the
		// request was recorded with an empty finish_reason.
		{
			"event-framed anthropic end turn",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}",
			"stop", false,
		},
		{
			"event-framed anthropic tool use",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}",
			"tool_calls", false,
		},
		{
			"event-framed anthropic max tokens",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"}}",
			"length", false,
		},
		{
			"event-framed anthropic with id and comment",
			": keep-alive\nevent: message_delta\nid: 7\ndata: {\"delta\":{\"stop_reason\":\"end_turn\"}}",
			"stop", false,
		},
		{
			"event-framed anthropic message stop has no reason",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}",
			"", false,
		},
		{
			"responses completed message",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\"}]}}",
			"stop", false,
		},
		{
			"responses completed with function call",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"reasoning\"},{\"type\":\"function_call\",\"name\":\"bash\"}]}}",
			"tool_calls", false,
		},
		{
			"responses incomplete max output tokens",
			"event: response.incomplete\ndata: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"max_output_tokens\"},\"output\":[{\"type\":\"message\"}]}}",
			"length", false,
		},
		{
			"responses incomplete content filter",
			"event: response.incomplete\ndata: {\"type\":\"response.incomplete\",\"response\":{\"status\":\"incomplete\",\"incomplete_details\":{\"reason\":\"content_filter\"},\"output\":[]}}",
			"content_filter", false,
		},
		{
			"multi-line data payload",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\ndata: \"response\":{\"status\":\"completed\"}}",
			"stop", false,
		},
		{
			"non-streaming responses body completed",
			`{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message"}]}`,
			"stop", false,
		},
		{
			"non-streaming responses body with function call",
			`{"id":"resp_1","object":"response","status":"completed","output":[{"type":"function_call","name":"bash"}]}`,
			"tool_calls", false,
		},
		{
			"non-streaming responses body incomplete",
			`{"id":"resp_1","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message"}]}`,
			"length", false,
		},
		{
			"openai chat frame that also carries an event line",
			"event: message\ndata: {\"choices\":[{\"finish_reason\":\"stop\"}]}",
			"stop", false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason, done := extractStreamState([]byte(tt.body))
			if reason != tt.wantReason || done != tt.wantDone {
				t.Fatalf("extractStreamState() = %q, %v; want %q, %v",
					reason, done, tt.wantReason, tt.wantDone)
			}
		})
	}
}
