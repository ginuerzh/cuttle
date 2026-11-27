package rewriter

import "testing"

func TestShapeOverflow(t *testing.T) {
	tests := []struct {
		name    string
		inbound string
		body    string
		want    string
	}{
		{
			name:    "openai body to anthropic client",
			inbound: "anthropic",
			body:    `{"error":{"message":"This model's maximum context length is 8192 tokens.","type":"invalid_request_error","code":"context_length_exceeded"}}`,
			want:    `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: This model's maximum context length is 8192 tokens. (model context: 131072 tokens)"}}`,
		},
		{
			name:    "anthropic body to openai client",
			inbound: "openai-chat",
			body:    `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens"}}`,
			want:    `{"error":{"message":"prompt is too long: 210000 tokens (model context: 131072 tokens)","type":"invalid_request_error","param":null,"code":"context_length_exceeded"}}`,
		},
		{
			name:    "anthropic body to responses client",
			inbound: "openai-responses",
			body:    `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens"}}`,
			want:    `{"error":{"message":"prompt is too long: 210000 tokens (model context: 131072 tokens)","type":"invalid_request_error","param":null,"code":"context_length_exceeded"}}`,
		},
		{
			name:    "gemini client",
			inbound: "gemini",
			body:    `{"error":{"message":"input token count exceeds the maximum","code":400}}`,
			want:    `{"error":{"code":400,"message":"input token count exceeds the maximum (model context: 131072 tokens)","status":"INVALID_ARGUMENT"}}`,
		},
		{
			name:    "not an overflow",
			inbound: "anthropic",
			body:    `{"error":{"message":"rate limit exceeded","type":"rate_limit_error"}}`,
			want:    "",
		},
		{
			name:    "byte cap is not an overflow",
			inbound: "anthropic",
			body:    `{"error":{"message":"request body is too large: 40.1 MB over the 32 MB limit"}}`,
			want:    "",
		},
		{
			name:    "unknown inbound",
			inbound: "",
			body:    `{"error":{"message":"maximum context length exceeded"}}`,
			want:    "",
		},
		{
			name:    "not an error envelope",
			inbound: "anthropic",
			body:    `{"type":"message","content":[{"type":"text","text":"context window"}]}`,
			want:    "",
		},
		{
			name:    "non-json",
			inbound: "anthropic",
			body:    `<html>502 Bad Gateway</html>`,
			want:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shapeOverflow([]byte(tt.body), tt.inbound, 131072)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("shapeOverflow = %s, want nil", got)
				}
				return
			}
			if string(got) != tt.want {
				t.Fatalf("shapeOverflow = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestShapeOverflowKeepsExistingPrefixAndNumber(t *testing.T) {
	body := []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 131072 tokens"}}`)
	got := shapeOverflow(body, "anthropic", 131072)
	if got != nil {
		t.Fatalf("shapeOverflow = %s, want nil (already shaped)", got)
	}
}
