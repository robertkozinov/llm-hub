package llm

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// jsonEqual compares JSON by meaning: key order is ignored and a missing key equals null.
func jsonEqual(t *testing.T, want, got []byte) {
	t.Helper()
	var w, g any
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not valid JSON: %v\n%s", err, want)
	}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not valid JSON: %v\n%s", err, got)
	}
	if !reflect.DeepEqual(dropNulls(w), dropNulls(g)) {
		t.Errorf("JSON differs\nwant: %s\n got: %s", want, got)
	}
}

func dropNulls(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, val := range v {
			if val != nil {
				out[k] = dropNulls(val)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, val := range v {
			out[i] = dropNulls(val)
		}
		return out
	default:
		return v
	}
}

func roundTrip[T any](t *testing.T, in string) (T, []byte) {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(in), &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return v, out
}

func TestRequest_RoundTripKeepsUnknownFields(t *testing.T) {
	in := `{"model":"m","messages":[{"role":"user","content":"hi","x_msg":1}],"user":"u1","logit_bias":{"5":1}}`
	req, out := roundTrip[ChatRequest](t, in)

	jsonEqual(t, []byte(in), out)
	for _, k := range []string{"user", "logit_bias"} {
		if _, ok := req.Extra[k]; !ok {
			t.Errorf("req.Extra has no %q: %v", k, req.Extra)
		}
	}
	if _, ok := req.Messages[0].Extra["x_msg"]; !ok {
		t.Errorf("Messages[0].Extra has no x_msg: %v", req.Messages[0].Extra)
	}
	if _, ok := req.Extra["model"]; ok {
		t.Error("known field model must not be in Extra")
	}
}

func TestRequest_FullRoundTrip(t *testing.T) {
	in := `{
		"model":"openai/gpt-4o","stream":true,"stream_options":{"include_usage":true},
		"messages":[
			{"role":"system","content":"be brief"},
			{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"c1","content":"ok"}
		],
		"tools":[{"type":"function","function":{"name":"f","description":"d","parameters":{"type":"object"},"strict":true}}],
		"tool_choice":"auto","temperature":0,"top_p":1,"max_tokens":10,"max_completion_tokens":20,
		"stop":["\n"],"seed":42,"n":1,"response_format":{"type":"json_object"}
	}`
	req, out := roundTrip[ChatRequest](t, in)

	jsonEqual(t, []byte(in), out)
	if req.Temperature == nil || *req.Temperature != 0 {
		t.Errorf("temperature 0 must be kept, got %v", req.Temperature)
	}
	if len(req.Extra) != 0 {
		t.Errorf("all fields are known, Extra = %v", req.Extra)
	}
}

func TestRequest_NestedUnknownFieldsKept(t *testing.T) {
	in := `{"model":"m",
		"stream_options":{"include_usage":true,"include_obfuscation":false},
		"tools":[{"type":"function","x_tool":1,"function":{"name":"f","x_fn":2}}],
		"messages":[
			{"role":"user","content":[{"type":"image_url","image_url":{"url":"u","x_img":3}}]},
			{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","x_tc":4,"function":{"name":"f","arguments":"{}","x_fc":5}}]}
		]}`
	req, out := roundTrip[ChatRequest](t, in)

	jsonEqual(t, []byte(in), out)
	checks := map[string]map[string]json.RawMessage{
		"include_obfuscation": req.StreamOptions.Extra,
		"x_tool":              req.Tools[0].Extra,
		"x_fn":                req.Tools[0].Function.Extra,
		"x_img":               req.Messages[0].Content.Parts[0].ImageURL.Extra,
		"x_tc":                req.Messages[1].ToolCalls[0].Extra,
		"x_fc":                req.Messages[1].ToolCalls[0].Function.Extra,
	}
	for key, extra := range checks {
		if _, ok := extra[key]; !ok {
			t.Errorf("%s lost: Extra = %s", key, extra)
		}
	}
}

func TestStreamOptions_UnknownFieldWithoutIncludeUsage(t *testing.T) {
	// include_usage false and absent mean the same; the unknown field must survive either way.
	opts, out := roundTrip[StreamOptions](t, `{"include_obfuscation":false}`)
	if opts.IncludeUsage {
		t.Error("IncludeUsage must be false")
	}
	if !strings.Contains(string(out), `"include_obfuscation":false`) {
		t.Errorf("include_obfuscation lost: %s", out)
	}
}

func TestContent_StringPartsNull(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		c, out := roundTrip[Content](t, `"hi"`)
		if c.Text == nil || *c.Text != "hi" || c.Parts != nil {
			t.Errorf("got %+v", c)
		}
		jsonEqual(t, []byte(`"hi"`), out)
	})
	t.Run("empty string", func(t *testing.T) {
		c, out := roundTrip[Content](t, `""`)
		if c.Text == nil || *c.Text != "" {
			t.Errorf("empty string must stay a string, got %+v", c)
		}
		jsonEqual(t, []byte(`""`), out)
	})
	t.Run("parts", func(t *testing.T) {
		in := `[{"type":"text","text":"a"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAA"}}]`
		c, out := roundTrip[Content](t, in)
		if c.Text != nil || len(c.Parts) != 2 {
			t.Fatalf("got %+v", c)
		}
		if c.Parts[1].ImageURL == nil || c.Parts[1].ImageURL.URL != "data:image/png;base64,AAA" {
			t.Errorf("image part: %+v", c.Parts[1])
		}
		jsonEqual(t, []byte(in), out)
	})
	t.Run("null", func(t *testing.T) {
		c, out := roundTrip[Content](t, `null`)
		if c.Text != nil || c.Parts != nil {
			t.Errorf("got %+v", c)
		}
		if string(out) != "null" {
			t.Errorf("Marshal = %s, want null", out)
		}
	})
	t.Run("wrong type", func(t *testing.T) {
		var c Content
		if err := json.Unmarshal([]byte(`42`), &c); err == nil {
			t.Error("want error for a number")
		}
	})
}

// A missing "content" and "content": null mean different things to some clients
// (a stream delta without content vs. an assistant message with only tool calls).
func TestMessage_ContentMissingVsNull(t *testing.T) {
	tests := []string{
		`{}`,
		`{"content":null}`,
		`{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]}`,
		`{"tool_calls":[{"index":0,"function":{"arguments":"{\"a\""}}]}`,
		`{"content":""}`,
	}
	for _, in := range tests {
		t.Run(in, func(t *testing.T) {
			if _, out := roundTrip[Message](t, in); string(out) != in {
				t.Errorf("round trip changed the message\n in: %s\nout: %s", in, out)
			}
		})
	}
}

func TestContentPart_KeepsUnknownFields(t *testing.T) {
	in := `{"type":"input_audio","input_audio":{"data":"AAA","format":"wav"}}`
	p, out := roundTrip[ContentPart](t, in)
	if _, ok := p.Extra["input_audio"]; !ok {
		t.Errorf("Extra = %v", p.Extra)
	}
	jsonEqual(t, []byte(in), out)
}

func TestToolCallDelta_IndexZeroKept(t *testing.T) {
	tc, out := roundTrip[ToolCall](t, `{"index":0,"function":{"arguments":"{\"a"}}`)
	if tc.Index == nil || *tc.Index != 0 {
		t.Fatalf("Index = %v, want pointer to 0", tc.Index)
	}
	if !strings.Contains(string(out), `"index":0`) {
		t.Errorf("Marshal lost index 0: %s", out)
	}
}

func TestResponse_RoundTripKeepsReasoningContent(t *testing.T) {
	in := `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"deepseek-reasoner",
		"choices":[{"index":0,"delta":{"role":"assistant","content":null,"reasoning_content":"думаю"},"finish_reason":null,"logprobs":null}]}`
	resp, out := roundTrip[ChatResponse](t, in)

	got, ok := resp.Choices[0].Delta.Extra["reasoning_content"]
	if !ok || string(got) != `"думаю"` {
		t.Errorf("Delta.Extra[reasoning_content] = %s", got)
	}
	jsonEqual(t, []byte(in), out)
}

func TestResponse_RoundTripKeepsUnknownFieldsEverywhere(t *testing.T) {
	in := `{"id":"c1","object":"chat.completion","created":1,"model":"m","x_top":1,"system_fingerprint":"fp",
		"choices":[{"index":0,"message":{"role":"assistant","content":"hello","refusal":null},"finish_reason":"stop","x_choice":2}],
		"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12,"prompt_tokens_details":{"cached_tokens":0}}}`
	resp, out := roundTrip[ChatResponse](t, in)

	jsonEqual(t, []byte(in), out)
	if _, ok := resp.Extra["x_top"]; !ok {
		t.Errorf("resp.Extra = %v", resp.Extra)
	}
	if _, ok := resp.Choices[0].Extra["x_choice"]; !ok {
		t.Errorf("Choices[0].Extra = %v", resp.Choices[0].Extra)
	}
	if _, ok := resp.Usage.Extra["prompt_tokens_details"]; !ok {
		t.Errorf("Usage.Extra = %v", resp.Usage.Extra)
	}
}

func TestResponse_FinishReasonNullIsWritten(t *testing.T) {
	out, err := json.Marshal(ChatResponse{Choices: []Choice{{Delta: &Message{}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"finish_reason":null`) {
		t.Errorf("chunk must contain finish_reason:null, got %s", out)
	}
}

func TestExtra_KnownFieldsWin(t *testing.T) {
	req := ChatRequest{
		Model: "real",
		Extra: map[string]json.RawMessage{"model": json.RawMessage(`"fake"`), "user": json.RawMessage(`"u1"`)},
	}
	out, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	jsonEqual(t, []byte(`{"model":"real","messages":null,"user":"u1"}`), out)
}

func TestAPIError_JSON(t *testing.T) {
	body := ErrorBody{Error: &APIError{HTTPStatus: 502, Message: "m", Type: "api_error", Code: "provider_auth_failed"}}
	out, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"error":{"message":"m","type":"api_error","code":"provider_auth_failed"}}`
	if string(out) != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
	if body.Error.Error() == "" {
		t.Error("Error() must not be empty")
	}
}
