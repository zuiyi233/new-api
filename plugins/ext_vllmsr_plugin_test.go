package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const vllmSRPluginPath = "ext/vllm-sr/plugin.js"

func loadVLLMSRPlugin(t *testing.T) (*jsplugin.LoadedPlugin, string) {
	t.Helper()
	source, err := os.ReadFile(vllmSRPluginPath)
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().Register(string(source), jsplugin.Options{})
	require.NoError(t, err)
	return plugin, string(source)
}

func TestExtVLLMSRPluginLintAndMeta(t *testing.T) {
	plugin, source := loadVLLMSRPlugin(t)
	assert.Equal(t, "vllm-sr", plugin.Meta.Key)
	assert.Equal(t, "1.0.0", plugin.Meta.Version)
	assert.True(t, plugin.Meta.HasTransformPart())
	require.Len(t, plugin.Meta.Relay, 1)
	assert.Equal(t, "/v1/chat/completions", plugin.Meta.Relay[0].IncomingPath)
	assert.Equal(t, "/v1/systemone", plugin.Meta.Relay[0].UpstreamPath)
	assert.Equal(t, "plugin", plugin.Meta.Relay[0].Converter)
	assert.Contains(t, plugin.Meta.Models, "d3-flash")
	assert.Contains(t, plugin.Meta.Models, "vela3-turbo")
	assert.Contains(t, plugin.Meta.Models, "mobius-1")

	var stdout, stderr bytes.Buffer
	require.Equal(t, 0, jsplugin.RunCLI([]string{"lint", vllmSRPluginPath}, &stdout, &stderr))
	assert.Contains(t, stdout.String(), "plugin vllm-sr@1.0.0 is valid")
	assert.Empty(t, stderr.String())

	_ = source
}

func TestExtVLLMSRPluginConvertRequest(t *testing.T) {
	plugin, _ := loadVLLMSRPlugin(t)
	ctx := context.Background()
	hookCtx := jsplugin.HookContext{BaseURL: "https://app.vllm-sr.ai", Path: "/v1/chat/completions"}

	converted, err := plugin.CallConvertRequest(ctx, hookCtx, jsplugin.ConvertInput{
		Model: "d3-flash",
		Body: []byte(`{
			"model":"d3-flash",
			"messages":[
				{"role":"system","content":"be brief"},
				{"role":"user","content":[{"type":"text","text":"hello "},{"type":"image_url","image_url":{"url":"x"}},{"type":"text","text":"world"}]},
				{"role":"assistant","content":null}
			],
			"questions":{"decision":{"type":"choice","criteria":{"yes":"affirm","no":"negate"}}},
			"images":["img"],
			"instructions":"must not be forwarded",
			"stream":false
		}`),
	})
	require.NoError(t, err)
	assert.Equal(t, "https://app.vllm-sr.ai/v1/systemone", converted.URL)
	assert.Empty(t, converted.Path)
	require.NotNil(t, converted.Stream)
	assert.False(t, *converted.Stream)
	assert.Equal(t, "NewAPI-vLLMSR-Adaptor/1.0", converted.Headers["User-Agent"])
	assert.JSONEq(t, `{"model":"d3-flash"}`, string(converted.State))

	var body map[string]any
	require.NoError(t, json.Unmarshal(converted.Body, &body))
	assert.Equal(t, "vllm-sr/d3-flash", body["model"])
	assert.Equal(t, "system: be brief\nuser: hello world\nassistant: ", body["state"])
	assert.Contains(t, string(converted.Body), `"questions":{"decision":{"type":"choice","criteria":{"yes":"affirm","no":"negate"}}}`)
	assert.Equal(t, []any{"img"}, body["images"])
	_, hasInstructions := body["instructions"]
	assert.False(t, hasInstructions)
	_, hasVideos := body["videos"]
	assert.False(t, hasVideos)

	// Already-prefixed model is not prefixed twice; trailing / and /v1 are normalized.
	converted, err = plugin.CallConvertRequest(ctx, jsplugin.HookContext{BaseURL: "https://app.vllm-sr.ai/v1/"}, jsplugin.ConvertInput{
		Model: "vllm-sr/d3-turbo",
		Body:  []byte(`{"messages":[],"questions":{"q":{"type":"choice"}}}`),
	})
	require.NoError(t, err)
	assert.Equal(t, "https://app.vllm-sr.ai/v1/systemone", converted.URL)
	assert.Contains(t, string(converted.Body), `"model":"vllm-sr/d3-turbo"`)

	// Empty base URL falls back to the plugin's documented endpoint.
	converted, err = plugin.CallConvertRequest(ctx, jsplugin.HookContext{}, jsplugin.ConvertInput{
		Model: "d3",
		Body:  []byte(`{"messages":[],"questions":{"q":{"type":"choice"}}}`),
	})
	require.NoError(t, err)
	assert.Equal(t, "https://decision.vllm-sr.ai/v1/systemone", converted.URL)

	// Explicit null images/videos stay present as raw null, matching the old adaptor.
	converted, err = plugin.CallConvertRequest(ctx, hookCtx, jsplugin.ConvertInput{
		Model: "d3",
		Body:  []byte(`{"messages":[],"questions":{"q":{"type":"choice"}},"images":null,"videos":null}`),
	})
	require.NoError(t, err)
	assert.Contains(t, string(converted.Body), `"images":null`)
	assert.Contains(t, string(converted.Body), `"videos":null`)

	for name, input := range map[string]jsplugin.ConvertInput{
		"stream flag": {Model: "d3", Stream: true, Body: []byte(`{"messages":[],"questions":{"q":{"type":"choice"}}}`)},
		"stream body": {Model: "d3", Body: []byte(`{"stream":true,"messages":[],"questions":{"q":{"type":"choice"}}}`)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := plugin.CallConvertRequest(ctx, hookCtx, input)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "streaming is not supported")
		})
	}

	for name, raw := range map[string]string{
		"missing": `{"messages":[]}`,
		"null":    `{"messages":[],"questions":null}`,
		"empty":   `{"messages":[],"questions":{}}`,
		"array":   `{"messages":[],"questions":[]}`,
		"string":  `{"messages":[],"questions":"q"}`,
	} {
		t.Run("questions "+name, func(t *testing.T) {
			_, err := plugin.CallConvertRequest(ctx, hookCtx, jsplugin.ConvertInput{Model: "d3", Body: []byte(raw)})
			require.Error(t, err)
			assert.Contains(t, err.Error(), `"questions" object`)
		})
	}
}

func TestExtVLLMSRPluginConvertResponse(t *testing.T) {
	plugin, _ := loadVLLMSRPlugin(t)
	ctx := context.Background()
	hookCtx := jsplugin.HookContext{BaseURL: "https://app.vllm-sr.ai", Path: "/v1/chat/completions", State: json.RawMessage(`{"model":"d3-flash"}`)}
	headers := map[string]string{"Content-Type": "application/json"}

	reply, upstreamErr, err := plugin.CallConvertResponse(ctx, hookCtx, 200, headers,
		[]byte(`{"answers":{"decision":"yes","score":0.9},"usage":{"input_tokens":123,"output_tokens":0}}`))
	require.NoError(t, err)
	require.Nil(t, upstreamErr)
	assert.Equal(t, "application/json", reply.ContentType)
	var body map[string]any
	require.NoError(t, json.Unmarshal(reply.Body, &body))
	assert.Equal(t, "chat.completion", body["object"])
	assert.Equal(t, "d3-flash", body["model"])
	assert.Contains(t, body["id"].(string), "vllmsr-")
	choices := body["choices"].([]any)
	require.Len(t, choices, 1)
	choice := choices[0].(map[string]any)
	assert.Equal(t, "stop", choice["finish_reason"])
	message := choice["message"].(map[string]any)
	assert.Equal(t, "assistant", message["role"])
	assert.JSONEq(t, `{"decision":"yes","score":0.9}`, message["content"].(string))
	usage := body["usage"].(map[string]any)
	assert.Equal(t, float64(123), usage["prompt_tokens"])
	assert.Equal(t, float64(0), usage["completion_tokens"])
	assert.Equal(t, float64(123), usage["total_tokens"])

	reply, upstreamErr, err = plugin.CallConvertResponse(ctx, hookCtx, 200, headers,
		[]byte(`{"answers":"ok","usage":{"input_tokens":100,"output_tokens":7}}`))
	require.NoError(t, err)
	require.Nil(t, upstreamErr)
	require.NoError(t, json.Unmarshal(reply.Body, &body))
	usage = body["usage"].(map[string]any)
	assert.Equal(t, float64(100), usage["prompt_tokens"])
	assert.Equal(t, float64(7), usage["completion_tokens"])
	assert.Equal(t, float64(107), usage["total_tokens"])

	// Missing usage stays zero rather than failing the request.
	_, upstreamErr, err = plugin.CallConvertResponse(ctx, hookCtx, 200, headers, []byte(`{"answers":{}}`))
	require.NoError(t, err)
	require.Nil(t, upstreamErr)

	for name, tc := range map[string]struct {
		status     int
		body       string
		code       string
		statusWant int
	}{
		"non-json":        {200, "not json", "bad_response_body", 502},
		"missing answers": {200, `{"usage":{"input_tokens":1}}`, "bad_response_body", 502},
		"malformed usage": {200, `{"answers":{},"usage":"oops"}`, "bad_response_body", 502},
		"negative usage":  {200, `{"answers":{},"usage":{"input_tokens":-1}}`, "bad_response_body", 502},
		"float usage":     {200, `{"answers":{},"usage":{"input_tokens":1.5}}`, "bad_response_body", 502},
		"upstream 400":    {400, `{"error":"bad"}`, "", 400},
		"upstream 503":    {503, `unavailable`, "", 503},
		"upstream 302":    {302, ``, "", 502},
	} {
		t.Run(name, func(t *testing.T) {
			_, upstreamErr, err := plugin.CallConvertResponse(ctx, hookCtx, tc.status, headers, []byte(tc.body))
			require.NoError(t, err)
			require.NotNil(t, upstreamErr)
			assert.Equal(t, tc.statusWant, upstreamErr.Status)
			if tc.code != "" {
				assert.Equal(t, tc.code, upstreamErr.Code)
			}
		})
	}

	_, _, upstreamErr, err = plugin.CallConvertStreamEvent(ctx, hookCtx, &jsplugin.StreamEvent{Data: "{}"}, false)
	require.NoError(t, err)
	require.NotNil(t, upstreamErr)
	assert.Equal(t, 502, upstreamErr.Status)
	assert.Equal(t, "unsupported_stream", upstreamErr.Code)
}

func TestExtVLLMSRPluginIngress(t *testing.T) {
	plugin, _ := loadVLLMSRPlugin(t)
	ctx := jsplugin.TransformContext{
		Stage:    "ingress",
		Format:   "openai",
		Path:     "/v1/chat/completions",
		Model:    "d3-flash",
		Instance: jsplugin.TransformInstance{ID: "rp_test", Name: "vllm-sr"},
	}
	call := func(body string) jsplugin.TransformResult {
		t.Helper()
		result, err := plugin.CallTransform(context.Background(), ctx, jsplugin.TransformRequest{Body: json.RawMessage(body)})
		require.NoError(t, err)
		return result
	}

	result := call(`{"model":"d3-flash","messages":[{"role":"user","content":"hi"}],"questions":{"q":{"type":"choice"}}}`)
	assert.Equal(t, "continue", result.Action)

	result = call(`{"model":"d3-flash","stream":true,"messages":[],"questions":{"q":{"type":"choice"}}}`)
	assert.Equal(t, "reject", result.Action)
	assert.Equal(t, "vllm_sr_stream_unsupported", result.Code)
	assert.LessOrEqual(t, len(result.Message), 256)
	assert.Contains(t, result.Message, "streaming is not supported")

	result = call(`{"model":"d3-flash","messages":[]}`)
	assert.Equal(t, "reject", result.Action)
	assert.Equal(t, "vllm_sr_questions_required", result.Code)
	assert.LessOrEqual(t, len(result.Message), 256)
	assert.Contains(t, result.Message, "questions")

	// Requests for other models are untouched even if the instance is global.
	result = call(`{"model":"gpt-4o","stream":true,"messages":[]}`)
	assert.Equal(t, "continue", result.Action)
	result, err := plugin.CallTransform(context.Background(), jsplugin.TransformContext{
		Stage: "ingress", Format: "openai", Path: "/v1/responses", Model: "d3-flash",
	}, jsplugin.TransformRequest{Body: json.RawMessage(`{"model":"d3-flash","stream":true}`)})
	require.NoError(t, err)
	assert.Equal(t, "continue", result.Action)
}

func TestExtVLLMSRPluginConcurrentIsolation(t *testing.T) {
	plugin, _ := loadVLLMSRPlugin(t)
	ctx := context.Background()
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			model := "d3-flash"
			body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"req-%d"}],"questions":{"q%d":{"type":"choice"}}}`, model, id, id)
			converted, err := plugin.CallConvertRequest(ctx, jsplugin.HookContext{BaseURL: "https://app.vllm-sr.ai"}, jsplugin.ConvertInput{Model: model, Body: []byte(body)})
			if err != nil {
				errs <- err
				return
			}
			if !strings.Contains(string(converted.Body), fmt.Sprintf("user: req-%d", id)) ||
				!strings.Contains(string(converted.Body), fmt.Sprintf(`"q%d"`, id)) ||
				!strings.Contains(string(converted.Body), `"model":"vllm-sr/d3-flash"`) {
				errs <- fmt.Errorf("request %d body mismatch: %s", id, converted.Body)
				return
			}
			reply, upstreamErr, err := plugin.CallConvertResponse(ctx, jsplugin.HookContext{State: converted.State}, 200, map[string]string{"Content-Type": "application/json"},
				[]byte(fmt.Sprintf(`{"answers":{"id":%d},"usage":{"input_tokens":%d,"output_tokens":0}}`, id, id+1)))
			if err != nil || upstreamErr != nil {
				errs <- fmt.Errorf("response %d: err=%v upstream=%v", id, err, upstreamErr)
				return
			}
			var parsed map[string]any
			if err := json.Unmarshal(reply.Body, &parsed); err != nil {
				errs <- err
				return
			}
			content := parsed["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)["content"].(string)
			if !strings.Contains(content, fmt.Sprintf(`"id":%d`, id)) {
				errs <- fmt.Errorf("response %d content mismatch: %s", id, content)
				return
			}
			usage := parsed["usage"].(map[string]any)
			if usage["prompt_tokens"].(float64) != float64(id+1) {
				errs <- fmt.Errorf("response %d usage mismatch: %v", id, usage)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}
