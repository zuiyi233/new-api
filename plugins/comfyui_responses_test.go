package plugins_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	comfyUIMusicModel = "comfyui-yue2"
	comfyUIVideoModel = "comfyui-minimax-h3"
	comfyUIImageModel = "comfyui-image"
	comfyUIBaseURL    = "http://127.0.0.1:8188"
)

func loadComfyUIPlugin(t *testing.T) (*jsplugin.LoadedPlugin, *jsplugin.Registry) {
	t.Helper()
	source, err := builtinplugins.Source("comfyui")
	require.NoError(t, err)
	registry := jsplugin.NewRegistry()
	plugin, err := registry.RegisterFactory(source, jsplugin.Options{Key: "comfyui"})
	require.NoError(t, err)
	return plugin, registry
}

// callComfyUIRaw marshals the hook result through the host JSON codec so
// numbers come back deterministically as float64, matching how the host
// observes hook results.
func callComfyUIRaw(t *testing.T, plugin *jsplugin.LoadedPlugin, hook string, args ...any) any {
	t.Helper()
	value, err := plugin.Engine.Call(t.Context(), hook, args...)
	require.NoError(t, err)
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, common.Unmarshal(encoded, &decoded))
	return decoded
}

func callComfyUIProtocol(t *testing.T, plugin *jsplugin.LoadedPlugin, protocol, hook string, args ...any) any {
	t.Helper()
	value, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{protocol, hook}, args...)
	require.NoError(t, err)
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, common.Unmarshal(encoded, &decoded))
	return decoded
}

func callComfyUINative(t *testing.T, plugin *jsplugin.LoadedPlugin, member string, args ...any) any {
	t.Helper()
	value, err := plugin.Engine.CallPath(t.Context(), "native", []string{member}, args...)
	require.NoError(t, err)
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	var decoded any
	require.NoError(t, common.Unmarshal(encoded, &decoded))
	return decoded
}

func TestComfyUIManifestAndBindings(t *testing.T) {
	plugin, registry := loadComfyUIPlugin(t)

	t.Run("declares the documented manifest", func(t *testing.T) {
		assert.Equal(t, "comfyui", plugin.Meta.Key)
		assert.Equal(t, "ComfyUI", plugin.Meta.Name)
		assert.Equal(t, "1.0.1", plugin.Meta.Version)
		assert.Equal(t, "per_task", plugin.Meta.FetchMode)
		// No default base URL: the channel must point at the real ComfyUI
		// server explicitly instead of silently targeting the gateway host.
		assert.Empty(t, plugin.Meta.BaseURL)
		assert.ElementsMatch(t, []string{comfyUIMusicModel, comfyUIVideoModel, comfyUIImageModel}, plugin.Meta.Models)
		protocols := make([]string, 0, len(plugin.Meta.Protocols))
		for _, claim := range plugin.Meta.Protocols {
			protocols = append(protocols, claim.Name)
		}
		assert.Equal(t, []string{"openai_video"}, protocols)
	})

	t.Run("binds the native music routes", func(t *testing.T) {
		binding, found := registry.Generation().LookupDeclaredRoute("POST", "/comfyui/v1/music")
		require.True(t, found)
		assert.Same(t, plugin, binding.Plugin)
		assert.Equal(t, jsplugin.RouteTypeSubmit, binding.Route.Type)
		assert.Equal(t, "decodeMusicSubmit", binding.Route.Decode)
		assert.Equal(t, "renderMusicCreated", binding.Route.Render)
		assert.ElementsMatch(t, []string{comfyUIMusicModel}, binding.Route.Models)

		queryBinding, found := registry.Generation().LookupDeclaredRoute("GET", "/comfyui/v1/music/:task_id")
		require.True(t, found)
		assert.Same(t, plugin, queryBinding.Plugin)
		assert.Equal(t, jsplugin.RouteTypeQuery, queryBinding.Route.Type)
		assert.Equal(t, "renderMusicTask", queryBinding.Route.Render)
		assert.Equal(t, "task_id", queryBinding.Route.TaskIDParam)
	})

	t.Run("binds the native image routes", func(t *testing.T) {
		binding, found := registry.Generation().LookupDeclaredRoute("POST", "/comfyui/v1/image")
		require.True(t, found)
		assert.Same(t, plugin, binding.Plugin)
		assert.Equal(t, jsplugin.RouteTypeSubmit, binding.Route.Type)
		assert.Equal(t, "decodeImageSubmit", binding.Route.Decode)
		assert.Equal(t, "renderImageCreated", binding.Route.Render)
		assert.ElementsMatch(t, []string{comfyUIImageModel}, binding.Route.Models)

		queryBinding, found := registry.Generation().LookupDeclaredRoute("GET", "/comfyui/v1/image/:task_id")
		require.True(t, found)
		assert.Same(t, plugin, queryBinding.Plugin)
		assert.Equal(t, jsplugin.RouteTypeQuery, queryBinding.Route.Type)
		assert.Equal(t, "renderImageTask", queryBinding.Route.Render)
		assert.Equal(t, "task_id", queryBinding.Route.TaskIDParam)
	})

	t.Run("selects one usage profile per model", func(t *testing.T) {
		families := []struct {
			model  string
			fields []string
		}{
			{comfyUIMusicModel, []string{"clips"}},
			{comfyUIVideoModel, []string{"seconds"}},
			{comfyUIImageModel, []string{"image_count"}},
		}
		for _, family := range families {
			t.Run(family.model, func(t *testing.T) {
				schema, examples := plugin.Meta.UsageForModel(family.model)
				assert.Equal(t, family.fields, slices.Sorted(maps.Keys(schema)))
				assert.NotEmpty(t, examples)
			})
		}
	})

	t.Run("claims every model on the host video protocol", func(t *testing.T) {
		for _, model := range plugin.Meta.Models {
			binding, claimed := registry.Generation().LookupEndpoint("POST", "/v1/videos", model)
			require.True(t, claimed, model)
			assert.Same(t, plugin, binding.Plugin)
			assert.Equal(t, "openai_video", binding.Protocol)
		}
	})
}

func comfyUIMusicSubmitContext(requestBody map[string]any) map[string]any {
	return map[string]any{
		"baseUrl":       comfyUIBaseURL,
		"model":         comfyUIMusicModel,
		"upstreamModel": comfyUIMusicModel,
		"requestBody":   requestBody,
	}
}

func TestComfyUIMusicSubmitChain(t *testing.T) {
	plugin, _ := loadComfyUIPlugin(t)

	decodeContext := map[string]any{
		"body": map[string]any{"kind": "json", "value": map[string]any{
			"model":        comfyUIMusicModel,
			"lyrics":       "Stay with me tonight",
			"style":        "soft piano",
			"max_duration": 90,
			"seed":         42,
		}},
	}
	intent := callComfyUINative(t, plugin, "decodeMusicSubmit", decodeContext).(map[string]any)
	assert.Equal(t, "submit", intent["kind"])
	assert.Equal(t, comfyUIMusicModel, intent["model"])
	assert.Equal(t, "music", intent["action"])
	requestBody, ok := intent["requestBody"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Stay with me tonight", requestBody["lyrics"])
	assert.Equal(t, "soft piano", requestBody["style"])
	assert.Equal(t, float64(90), requestBody["max_duration"])
	assert.Equal(t, float64(42), requestBody["seed"])

	t.Run("rejects music without lyrics or style", func(t *testing.T) {
		_, err := plugin.Engine.CallPath(t.Context(), "native", []string{"decodeMusicSubmit"}, map[string]any{
			"body": map[string]any{"kind": "json", "value": map[string]any{"model": comfyUIMusicModel, "max_duration": 60}},
		})
		require.ErrorContains(t, err, "lyrics or style is required")
	})

	t.Run("bounds max_duration", func(t *testing.T) {
		_, err := plugin.Engine.CallPath(t.Context(), "native", []string{"decodeMusicSubmit"}, map[string]any{
			"body": map[string]any{"kind": "json", "value": map[string]any{"model": comfyUIMusicModel, "lyrics": "x", "max_duration": 601}},
		})
		require.ErrorContains(t, err, "max_duration must be between 1 and 600")
	})

	t.Run("builds a per-task workflow and unique prefix", func(t *testing.T) {
		first := callComfyUIRaw(t, plugin, "buildSubmitRequest", comfyUIMusicSubmitContext(requestBody)).(map[string]any)
		second := callComfyUIRaw(t, plugin, "buildSubmitRequest", comfyUIMusicSubmitContext(requestBody)).(map[string]any)
		assert.Equal(t, comfyUIBaseURL+"/prompt", first["url"])
		assert.Equal(t, "POST", first["method"])
		headers, ok := first["headers"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "application/json", headers["Content-Type"])
		assert.NotContains(t, headers, "Authorization")

		body, ok := first["body"].(map[string]any)
		require.True(t, ok)
		clientID, _ := body["client_id"].(string)
		assert.Contains(t, clientID, "newapi-")
		workflow, ok := body["prompt"].(map[string]any)
		require.True(t, ok)
		node2, ok := workflow["2"].(map[string]any)
		require.True(t, ok)
		node2Inputs, ok := node2["inputs"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "Stay with me tonight", node2Inputs["lyrics"])
		assert.Equal(t, "soft piano", node2Inputs["style"])
		assert.Equal(t, float64(90), node2Inputs["max_duration"])
		assert.Equal(t, float64(42), node2Inputs["seed"])
		node5, ok := workflow["5"].(map[string]any)
		require.True(t, ok)
		node5Inputs, ok := node5["inputs"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, float64(42), node5Inputs["seed"], "the sampler seed mirrors the generation seed")
		// The template latent node stays untouched.
		node4, ok := workflow["4"].(map[string]any)
		require.True(t, ok)
		node4Inputs, ok := node4["inputs"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, []any{"2", float64(1)}, node4Inputs["seconds"])
		assert.Equal(t, float64(1), node4Inputs["batch_size"])

		node7, ok := workflow["7"].(map[string]any)
		require.True(t, ok)
		node7Inputs, ok := node7["inputs"].(map[string]any)
		require.True(t, ok)
		firstPrefix, _ := node7Inputs["filename_prefix"].(string)
		assert.Contains(t, firstPrefix, "newapi/music-")
		secondWorkflow := second["body"].(map[string]any)["prompt"].(map[string]any)
		secondPrefix := secondWorkflow["7"].(map[string]any)["inputs"].(map[string]any)["filename_prefix"].(string)
		assert.NotEqual(t, firstPrefix, secondPrefix, "every task gets its own output prefix")
	})

	t.Run("parses the submit acknowledgement", func(t *testing.T) {
		parsed := callComfyUIRaw(t, plugin, "parseSubmitResponse", comfyUIMusicSubmitContext(requestBody), map[string]any{
			"statusCode": 200,
			"body":       map[string]any{"prompt_id": "abc-123", "number": 1},
		}).(map[string]any)
		assert.Equal(t, "abc-123", parsed["taskId"])
		taskData, ok := parsed["taskData"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "abc-123", taskData["prompt_id"])
	})

	t.Run("rejects a submit without prompt_id", func(t *testing.T) {
		_, err := plugin.Engine.Call(t.Context(), "parseSubmitResponse", comfyUIMusicSubmitContext(requestBody), map[string]any{
			"statusCode": 200,
			"body":       map[string]any{"number": 1},
		})
		require.ErrorContains(t, err, "prompt_id")
	})
}

func TestComfyUIHistoryParsing(t *testing.T) {
	plugin, _ := loadComfyUIPlugin(t)
	parse := func(t *testing.T, body string) map[string]any {
		t.Helper()
		var value any
		require.NoError(t, common.UnmarshalJsonStr(body, &value))
		return callComfyUIRaw(t, plugin, "parseTaskResult", map[string]any{"taskId": "abc-123"}, value).(map[string]any)
	}
	successHistory := `{
		"abc-123": {
			"prompt": {"1": {"class_type": "CheckpointLoaderSimple", "inputs": {"ckpt_name": "yue2_3b_bf16.safetensors"}}},
			"outputs": {
				"7": {"audio": [{"filename": "music_00001_.mp3", "subfolder": "recon", "type": "output"}]},
				"12": {"images": [{"filename": "video_00001_.mp4", "subfolder": "recon", "type": "output", "animated": true}]}
			},
			"status": {"status_str": "success", "completed": true}
		}
	}`

	t.Run("empty history means the prompt is still queued", func(t *testing.T) {
		result := parse(t, `{}`)
		assert.Equal(t, "IN_PROGRESS", result["status"])
		assert.Equal(t, "30%", result["progress"])
	})

	t.Run("success extracts output files", func(t *testing.T) {
		result := parse(t, successHistory)
		assert.Equal(t, "SUCCESS", result["status"])
		assert.Equal(t, "100%", result["progress"])
	})

	t.Run("execution error reports the failing node", func(t *testing.T) {
		result := parse(t, `{
			"abc-123": {
				"messages": [
					{"type": "execution_start", "data": {}},
					{"type": "execution_error", "data": {"node_id": "12", "node_type": "SaveVideo", "exception_message": "TypeError: SaveVideo.execute() missing 1 required positional argument: 'format'"}}
				],
				"status": {"status_str": "error", "completed": false}
			}
		}`)
		assert.Equal(t, "FAILURE", result["status"])
		assert.Equal(t, "100%", result["progress"])
		reason, _ := result["reason"].(string)
		assert.Contains(t, reason, "[SaveVideo]")
		assert.Contains(t, reason, "TypeError")
	})

	t.Run("accepts tuple shaped execution_error messages", func(t *testing.T) {
		result := parse(t, `{
			"abc-123": {
				"messages": [["execution_error", {"node_type": "KSampler", "exception_message": "boom"}]],
				"status": {"status_str": "error", "completed": false}
			}
		}`)
		assert.Equal(t, "FAILURE", result["status"])
		assert.Contains(t, result["reason"].(string), "[KSampler] boom")
	})

	t.Run("unrecognized status is not a poll success", func(t *testing.T) {
		result := parse(t, `{"abc-123": {"status": {"status_str": "weird"}}}`)
		assert.Equal(t, "UNKNOWN", result["status"])
		assert.Contains(t, result["reason"].(string), "unrecognized status: weird")
	})
}

func TestComfyUIArtifactsAndContent(t *testing.T) {
	plugin, _ := loadComfyUIPlugin(t)
	successHistory := map[string]any{
		"abc-123": map[string]any{
			"outputs": map[string]any{
				"7":  map[string]any{"audio": []any{map[string]any{"filename": "music_00001_.mp3", "subfolder": "recon", "type": "output"}}},
				"12": map[string]any{"images": []any{map[string]any{"filename": "video_00001_.mp4", "subfolder": "recon", "type": "output", "animated": true}}},
				"8":  map[string]any{"images": []any{map[string]any{"filename": "image 1.png", "subfolder": "", "type": "output"}}},
			},
			"status": map[string]any{"status_str": "success", "completed": true},
		},
	}

	t.Run("lists artifacts from the canonical files shape", func(t *testing.T) {
		task := map[string]any{
			"task_id": "t-public", "status": "SUCCESS",
			"data": map[string]any{"files": []any{
				map[string]any{"filename": "music_00001_.mp3", "subfolder": "recon", "type": "output", "kind": "audio"},
				map[string]any{"filename": "video_00001_.mp4", "subfolder": "recon", "type": "output", "kind": "video", "animated": true},
				map[string]any{"filename": "image_00001_.png", "subfolder": "recon", "type": "output", "kind": "image"},
			}},
		}
		artifacts := callComfyUIRaw(t, plugin, "listArtifacts", task).([]any)
		assert.Equal(t, []any{
			map[string]any{"key": "audio-0", "type": "audio", "mimeType": "audio/mpeg"},
			map[string]any{"key": "video-0", "type": "video", "mimeType": "video/mp4"},
			map[string]any{"key": "image-0", "type": "image"},
		}, artifacts)
	})

	t.Run("lists artifacts from the persisted history body", func(t *testing.T) {
		task := map[string]any{"task_id": "t-public", "status": "SUCCESS", "data": successHistory}
		artifacts := callComfyUIRaw(t, plugin, "listArtifacts", task).([]any)
		// History output nodes are keyed by node id, whose iteration order is
		// not guaranteed, so the artifact order is compared as a set.
		assert.ElementsMatch(t, []any{
			map[string]any{"key": "audio-0", "type": "audio", "mimeType": "audio/mpeg"},
			map[string]any{"key": "video-0", "type": "video", "mimeType": "video/mp4"},
			map[string]any{"key": "image-0", "type": "image"},
		}, artifacts)
	})

	t.Run("returns no artifacts before success", func(t *testing.T) {
		pending := map[string]any{"task_id": "t-public", "status": "IN_PROGRESS", "data": successHistory}
		assert.Empty(t, callComfyUIRaw(t, plugin, "listArtifacts", pending).([]any))
	})

	t.Run("builds an encoded /view content URL", func(t *testing.T) {
		contentCtx := map[string]any{
			"baseUrl":       comfyUIBaseURL,
			"artifactKey":   "image-0",
			"clientRequest": map[string]any{"method": "GET"},
			"data": map[string]any{"files": []any{
				map[string]any{"filename": "my image.png", "subfolder": "output", "type": "output", "kind": "image"},
			}},
		}
		descriptor := callComfyUIRaw(t, plugin, "buildContentRequest", contentCtx).(map[string]any)
		assert.Equal(t, "GET", descriptor["method"])
		assert.Equal(t, comfyUIBaseURL+"/view?filename=my%20image.png&subfolder=output&type=output", descriptor["url"])
		if headers, hasHeaders := descriptor["headers"]; hasHeaders {
			assert.NotContains(t, headers.(map[string]any), "Authorization")
		}
	})

	t.Run("resolves content files from the persisted history body", func(t *testing.T) {
		contentCtx := map[string]any{
			"baseUrl":       comfyUIBaseURL,
			"artifactKey":   "video-0",
			"clientRequest": map[string]any{"method": "GET"},
			"data":          successHistory,
		}
		descriptor := callComfyUIRaw(t, plugin, "buildContentRequest", contentCtx).(map[string]any)
		assert.Equal(t, comfyUIBaseURL+"/view?filename=video_00001_.mp4&subfolder=recon&type=output", descriptor["url"])
	})

	t.Run("sends the channel key as a Bearer credential only when set", func(t *testing.T) {
		const channelKey = "reverse-proxy-secret"
		keyedSubmit := comfyUIMusicSubmitContext(map[string]any{"model": comfyUIMusicModel, "lyrics": "x", "max_duration": 60})
		keyedSubmit["apiKey"] = channelKey
		submit := callComfyUIRaw(t, plugin, "buildSubmitRequest", keyedSubmit).(map[string]any)
		submitHeaders, ok := submit["headers"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "Bearer "+channelKey, submitHeaders["Authorization"])

		query := callComfyUIRaw(t, plugin, "buildQueryRequest", map[string]any{
			"baseUrl": comfyUIBaseURL, "apiKey": channelKey, "taskId": "prompt-1",
		}).(map[string]any)
		assert.Equal(t, "Bearer "+channelKey, query["headers"].(map[string]any)["Authorization"])

		content := callComfyUIRaw(t, plugin, "buildContentRequest", map[string]any{
			"baseUrl": comfyUIBaseURL, "apiKey": channelKey, "artifactKey": "image-0",
			"clientRequest": map[string]any{"method": "GET"},
			"data": map[string]any{"files": []any{
				map[string]any{"filename": "a.png", "subfolder": "newapi", "type": "output", "kind": "image"},
			}},
		}).(map[string]any)
		assert.Equal(t, "Bearer "+channelKey, content["headers"].(map[string]any)["Authorization"])
	})

	t.Run("rejects an unknown artifact key", func(t *testing.T) {
		_, err := plugin.Engine.Call(t.Context(), "buildContentRequest", map[string]any{
			"baseUrl": comfyUIBaseURL, "artifactKey": "image-5",
			"clientRequest": map[string]any{"method": "GET"}, "data": successHistory,
		})
		require.ErrorContains(t, err, "artifact_not_found")
	})
}

func TestComfyUIImageRoute(t *testing.T) {
	plugin, _ := loadComfyUIPlugin(t)
	submitContext := func(requestBody map[string]any) map[string]any {
		return map[string]any{
			"baseUrl":       comfyUIBaseURL,
			"model":         comfyUIImageModel,
			"upstreamModel": comfyUIImageModel,
			"requestBody":   requestBody,
		}
	}
	decodeSubmit := func(t *testing.T, body map[string]any) map[string]any {
		t.Helper()
		return callComfyUINative(t, plugin, "decodeImageSubmit", map[string]any{
			"body": map[string]any{"kind": "json", "value": body},
		}).(map[string]any)
	}

	t.Run("decodes an image submit", func(t *testing.T) {
		intent := decodeSubmit(t, map[string]any{
			"model": comfyUIImageModel, "prompt": "a cat", "n": 1, "size": "512x768", "negative_prompt": "blurry", "seed": 7,
		})
		assert.Equal(t, "submit", intent["kind"])
		assert.Equal(t, comfyUIImageModel, intent["model"])
		assert.Equal(t, "text_to_image", intent["action"])
		requestBody := intent["requestBody"].(map[string]any)
		assert.Equal(t, "a cat", requestBody["prompt"])
		assert.Equal(t, "512x768", requestBody["size"])
		assert.Equal(t, float64(1), requestBody["n"])
		assert.Equal(t, "blurry", requestBody["negative_prompt"])
		assert.Equal(t, float64(7), requestBody["seed"])
	})

	t.Run("defaults size to 512x768", func(t *testing.T) {
		intent := decodeSubmit(t, map[string]any{"model": comfyUIImageModel, "prompt": "a cat"})
		assert.Equal(t, "512x768", intent["requestBody"].(map[string]any)["size"])
	})

	t.Run("rejects more than one image", func(t *testing.T) {
		_, err := plugin.Engine.CallPath(t.Context(), "native", []string{"decodeImageSubmit"}, map[string]any{
			"body": map[string]any{"kind": "json", "value": map[string]any{"model": comfyUIImageModel, "prompt": "a cat", "n": 2}},
		})
		require.ErrorContains(t, err, "comfyui-image supports one image per request")
	})

	t.Run("rejects invalid sizes", func(t *testing.T) {
		for _, size := range []string{"255x768", "513x769", "832"} {
			_, err := plugin.Engine.CallPath(t.Context(), "native", []string{"decodeImageSubmit"}, map[string]any{
				"body": map[string]any{"kind": "json", "value": map[string]any{"model": comfyUIImageModel, "prompt": "p", "size": size}},
			})
			require.ErrorContains(t, err, "size")
		}
	})

	t.Run("builds a per-task image workflow", func(t *testing.T) {
		intent := decodeSubmit(t, map[string]any{
			"model": comfyUIImageModel, "prompt": "a cat", "size": "512x768", "seed": 7, "negative_prompt": "blurry",
		})
		descriptor := callComfyUIRaw(t, plugin, "buildSubmitRequest", submitContext(intent["requestBody"].(map[string]any))).(map[string]any)
		assert.Equal(t, comfyUIBaseURL+"/prompt", descriptor["url"])
		workflow := descriptor["body"].(map[string]any)["prompt"].(map[string]any)
		node2Inputs := workflow["2"].(map[string]any)["inputs"].(map[string]any)
		assert.Equal(t, "a cat", node2Inputs["text"])
		node3Inputs := workflow["3"].(map[string]any)["inputs"].(map[string]any)
		assert.Equal(t, "blurry", node3Inputs["text"])
		node4Inputs := workflow["4"].(map[string]any)["inputs"].(map[string]any)
		assert.Equal(t, float64(512), node4Inputs["width"])
		assert.Equal(t, float64(768), node4Inputs["height"])
		assert.Equal(t, float64(1), node4Inputs["batch_size"])
		node5Inputs := workflow["5"].(map[string]any)["inputs"].(map[string]any)
		assert.Equal(t, float64(7), node5Inputs["seed"])
		prefix := workflow["7"].(map[string]any)["inputs"].(map[string]any)["filename_prefix"].(string)
		assert.Contains(t, prefix, "newapi/image-")
	})

	t.Run("renders the native task envelope", func(t *testing.T) {
		created := callComfyUINative(t, plugin, "renderImageCreated", map[string]any{}, map[string]any{"task_id": "t-1", "status": "IN_PROGRESS"}).(map[string]any)
		assert.Equal(t, "t-1", created["task_id"])
		assert.Equal(t, "IN_PROGRESS", created["status"])

		task := map[string]any{
			"task_id": "t-1", "status": "SUCCESS", "progress": "100%", "created_at": 10, "updated_at": 20,
			"data": map[string]any{"prompt_id": "abc"},
		}
		status := callComfyUINative(t, plugin, "renderImageTask", map[string]any{}, task).(map[string]any)
		assert.Equal(t, "t-1", status["task_id"])
		assert.Equal(t, "comfyui", status["platform"])
		assert.Equal(t, "SUCCESS", status["status"])
		assert.Equal(t, "100%", status["progress"])
		assert.Equal(t, float64(10), status["created_at"])
	})
}

func TestComfyUIVideoProtocol(t *testing.T) {
	plugin, _ := loadComfyUIPlugin(t)
	decodeContext := func(body map[string]any) map[string]any {
		return map[string]any{
			"model": comfyUIVideoModel, "upstreamModel": comfyUIVideoModel,
			"body": map[string]any{"kind": "json", "value": body},
		}
	}
	decode := func(t *testing.T, body map[string]any) map[string]any {
		t.Helper()
		return callComfyUIProtocol(t, plugin, "openai_video", "decodeRequest", decodeContext(body)).(map[string]any)
	}

	t.Run("decodes a text-to-video request", func(t *testing.T) {
		intent := decode(t, map[string]any{"model": comfyUIVideoModel, "prompt": "a cat", "seconds": 10, "size": "1280x720"})
		assert.Equal(t, "submit", intent["kind"])
		assert.Equal(t, comfyUIVideoModel, intent["model"])
		assert.Equal(t, "text_to_video", intent["action"])
		requestBody := intent["requestBody"].(map[string]any)
		assert.Equal(t, "a cat", requestBody["prompt"])
		assert.Equal(t, float64(10), requestBody["seconds"])
		assert.Equal(t, "1280x720", requestBody["size"])
		assert.Equal(t, "custom", requestBody["resolution"])
	})

	t.Run("defaults seconds to 5", func(t *testing.T) {
		intent := decode(t, map[string]any{"model": comfyUIVideoModel, "prompt": "a cat"})
		assert.Equal(t, float64(5), intent["requestBody"].(map[string]any)["seconds"])
	})

	t.Run("rejects out-of-contract seconds", func(t *testing.T) {
		for _, seconds := range []any{0, 21, 2.5} {
			_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, decodeContext(map[string]any{
				"model": comfyUIVideoModel, "prompt": "a cat", "seconds": seconds,
			}))
			require.ErrorContains(t, err, "seconds must be an integer between 1 and 20")
		}
	})

	t.Run("validates and clamps sizes", func(t *testing.T) {
		valid := map[string]string{
			"832x480":   "832x480",
			"256x256":   "256x256",
			"1280x1280": "1280x1280",
		}
		for requested, canonical := range valid {
			intent := decode(t, map[string]any{"model": comfyUIVideoModel, "prompt": "p", "size": requested})
			assert.Equal(t, canonical, intent["requestBody"].(map[string]any)["size"], requested)
		}
		for _, size := range []string{"255x480", "1281x480", "832x481", "832", "832x480x2", "abc"} {
			t.Run(size, func(t *testing.T) {
				_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, decodeContext(map[string]any{
					"model": comfyUIVideoModel, "prompt": "p", "size": size,
				}))
				require.ErrorContains(t, err, "size")
			})
		}
	})

	t.Run("accepts a resolution preset and rejects unknown ones", func(t *testing.T) {
		intent := decode(t, map[string]any{"model": comfyUIVideoModel, "prompt": "p", "resolution": "480P", "size": "1280x720"})
		requestBody := intent["requestBody"].(map[string]any)
		assert.Equal(t, "480P", requestBody["resolution"])
		assert.Equal(t, "832x480", requestBody["size"], "a preset ignores the requested size")
		_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, decodeContext(map[string]any{
			"model": comfyUIVideoModel, "prompt": "p", "resolution": "123P",
		}))
		require.ErrorContains(t, err, "resolution must be one of")
	})

	t.Run("accepts custom resolution in any case and rejects invalid ones", func(t *testing.T) {
		for _, resolution := range []string{"custom", "CUSTOM", "Custom"} {
			intent := decode(t, map[string]any{"model": comfyUIVideoModel, "prompt": "p", "resolution": resolution, "size": "1280x720"})
			assert.Equal(t, "custom", intent["requestBody"].(map[string]any)["resolution"], resolution)
			assert.Equal(t, "1280x720", intent["requestBody"].(map[string]any)["size"], resolution)
		}
		_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, decodeContext(map[string]any{
			"model": comfyUIVideoModel, "prompt": "p", "resolution": "CUSTOMP",
		}))
		require.ErrorContains(t, err, "resolution must be one of")
	})

	t.Run("decodes multipart text fields without coercion", func(t *testing.T) {
		decodeMultipart := func(t *testing.T, fields map[string][]string) map[string]any {
			t.Helper()
			multipartContext := map[string]any{
				"model": comfyUIVideoModel, "upstreamModel": comfyUIVideoModel,
				"body": map[string]any{"kind": "multipart", "fields": fields, "files": []any{}},
			}
			return callComfyUIProtocol(t, plugin, "openai_video", "decodeRequest", multipartContext).(map[string]any)
		}
		// size is a text field; with resolution custom the raw "1280x720"
		// string must survive without Number() coercion turning it into NaN.
		withSize := decodeMultipart(t, map[string][]string{"model": {comfyUIVideoModel}, "prompt": {"a cat"}, "size": {"1280x720"}, "resolution": {"custom"}, "seconds": {"10"}})
		requestBody := withSize["requestBody"].(map[string]any)
		assert.Equal(t, "1280x720", requestBody["size"])
		assert.Equal(t, "custom", requestBody["resolution"])
		assert.Equal(t, float64(10), requestBody["seconds"])
		// A resolution preset is preserved verbatim and keeps the default size.
		withPreset := decodeMultipart(t, map[string][]string{"model": {comfyUIVideoModel}, "prompt": {"a cat"}, "resolution": {"480P"}})
		presetBody := withPreset["requestBody"].(map[string]any)
		assert.Equal(t, "480P", presetBody["resolution"])
		assert.Equal(t, "832x480", presetBody["size"])
	})

	t.Run("rejects models that belong to other endpoints with a readable message", func(t *testing.T) {
		_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"model": comfyUIMusicModel, "upstreamModel": comfyUIMusicModel,
			"body": map[string]any{"kind": "json", "value": map[string]any{"model": comfyUIMusicModel, "prompt": "x"}},
		})
		require.ErrorContains(t, err, "model comfyui-yue2 is not supported on the video endpoint; use comfyui-minimax-h3")
	})

	t.Run("rejects input reference files", func(t *testing.T) {
		multipartContext := map[string]any{
			"model": comfyUIVideoModel, "upstreamModel": comfyUIVideoModel,
			"body": map[string]any{
				"kind":   "multipart",
				"fields": map[string][]string{"model": {comfyUIVideoModel}, "prompt": {"a cat"}},
				"files":  []any{map[string]any{"field": "input_reference", "filename": "ref.png", "mimeType": "image/png", "size": 10}},
			},
		}
		_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, multipartContext)
		require.ErrorContains(t, err, "comfyui-minimax-h3 supports text-to-video only")
	})
}

func TestComfyUIUsageFacts(t *testing.T) {
	plugin, _ := loadComfyUIPlugin(t)
	extract := func(t *testing.T, ctx map[string]any) map[string]any {
		t.Helper()
		return callComfyUIRaw(t, plugin, "extractUsage", ctx).(map[string]any)
	}

	t.Run("music reserves one clip", func(t *testing.T) {
		facts := extract(t, map[string]any{
			"model": comfyUIMusicModel, "upstreamModel": comfyUIMusicModel,
			"requestBody": map[string]any{"model": comfyUIMusicModel, "lyrics": "x"},
		})
		assert.Equal(t, map[string]any{"clips": float64(1)}, facts)
	})

	t.Run("video reserves the validated seconds", func(t *testing.T) {
		facts := extract(t, map[string]any{
			"model": comfyUIVideoModel, "upstreamModel": comfyUIVideoModel,
			"requestBody": map[string]any{"model": comfyUIVideoModel, "prompt": "p", "seconds": 10},
		})
		assert.Equal(t, map[string]any{"seconds": float64(10)}, facts)
	})

	t.Run("image reserves one image", func(t *testing.T) {
		facts := extract(t, map[string]any{
			"model": comfyUIImageModel, "upstreamModel": comfyUIImageModel,
			"requestBody": map[string]any{"model": comfyUIImageModel, "prompt": "p"},
		})
		assert.Equal(t, map[string]any{"image_count": float64(1)}, facts)
	})

	t.Run("billing ratios are not derived from this plugin", func(t *testing.T) {
		value, err := plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
			"usagePurpose": "billing_ratios", "model": comfyUIVideoModel, "upstreamModel": comfyUIVideoModel,
			"requestBody": map[string]any{"model": comfyUIVideoModel, "prompt": "p", "seconds": 10},
		})
		require.NoError(t, err)
		assert.Nil(t, value)
	})

	t.Run("completion keeps the submission reservation", func(t *testing.T) {
		value, err := plugin.Engine.Call(t.Context(), "extractUsageOnComplete", nil, nil, map[string]any{"status_str": "success"})
		require.NoError(t, err)
		assert.Nil(t, value)
	})
}
