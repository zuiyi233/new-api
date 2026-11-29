package openai

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/request_plugin_setting"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// LOCAL-ONLY: the realtime usage aggregation must saturate instead of
// overflowing, and pending usage must never be silently dropped on any close
// path (see flushRealtimePendingUsage).

func TestAddRealtimeUsageSaturates(t *testing.T) {
	dst := &dto.RealtimeUsage{TotalTokens: common.MaxQuota - 1}
	src := &dto.RealtimeUsage{TotalTokens: 10}
	addRealtimeUsage(dst, src)
	assert.Equal(t, common.MaxQuota, dst.TotalTokens)
}

func TestHasRealtimeUsageSeesEveryBillableField(t *testing.T) {
	usage := &dto.RealtimeUsage{OutputTokenDetails: dto.OutputTokenDetails{ReasoningTokens: 7}}
	assert.True(t, hasRealtimeUsage(usage))
	assert.True(t, hasRealtimeUsage(&dto.RealtimeUsage{TotalTokens: 1}))
	assert.False(t, hasRealtimeUsage(&dto.RealtimeUsage{}))
	assert.False(t, hasRealtimeUsage(nil))
}

func TestCloneRealtimeUsageDoesNotShareStorage(t *testing.T) {
	usage := &dto.RealtimeUsage{
		TotalTokens:  100,
		InputTokens:  40,
		OutputTokens: 60,
	}
	clone := cloneRealtimeUsage(usage)
	require.NotNil(t, clone)
	addRealtimeUsage(clone, &dto.RealtimeUsage{TotalTokens: 1})
	assert.Equal(t, 100, usage.TotalTokens)
	assert.Equal(t, 101, clone.TotalTokens)
}

func TestNonEmptyRealtimeUsage(t *testing.T) {
	assert.Nil(t, nonEmptyRealtimeUsage(&dto.RealtimeUsage{}))
	assert.Nil(t, nonEmptyRealtimeUsage(nil))
	assert.Equal(t, 5, nonEmptyRealtimeUsage(&dto.RealtimeUsage{InputTokens: 5}).InputTokens)
}

// realtimeSessionPlugin writes "secret" out of what the client sends and
// masks "bad" in the text upstream answers with.
const realtimeSessionPlugin = `export const meta = {apiVersion: 1, key: "rt-session", name: "Session", version: "1.0.0", author: {name: "Test"}};
export function ingress(ctx, req) {
  const text = req.body.instructions;
  if (typeof text !== "string" || !text.includes("secret")) return {action: "continue"};
  return {action: "continue", effects: [{type: "json.patch", ops: [{op: "replace", path: "/instructions", value: text.replaceAll("secret", "[hidden]")}]}]};
}
export function reply(ctx, res) {
  const result = {action: "continue", mask: []};
  for (const output of res.outputs) {
    for (let i = output.text.indexOf("bad"); i >= 0; i = output.text.indexOf("bad", i + 1)) {
      result.mask.push({index: output.index, start: i, end: i + 3, category: "word"});
    }
  }
  return result;
}`

// newRealtimeSocketPair is one websocket pair: handler is the connection the
// relay session drives, peer the other end the test reads and writes.
func newRealtimeSocketPair(t *testing.T) (handler, peer *websocket.Conn) {
	t.Helper()
	ready := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		ready <- conn
	}))
	t.Cleanup(server.Close)
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/rt", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = peer.Close() })
	select {
	case handler = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the websocket pair was not established")
	}
	return handler, peer
}

// readRealtimeEvent is the next event a peer got.
func readRealtimeEvent(t *testing.T, conn *websocket.Conn) gjson.Result {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, message, err := conn.ReadMessage()
	require.NoError(t, err)
	return gjson.ParseBytes(message)
}

// A Realtime session runs the request plugins on both of its readers: the
// ingress stage on what the client sends, the reply check on what upstream
// answers, and the record of both lands on the session's log.
func TestRealtimeSessionRunsRequestPlugins(t *testing.T) {
	require.NoError(t, i18n.Init())
	plugin, err := jsplugin.DefaultRegistry.Register(realtimeSessionPlugin, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.Meta.Key) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: `[{"id":"rt","name":"Session","plugin":"rt-session","enabled":true,"global":true}]`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{request_plugin_setting.InstancesOption: "[]"}))
	})

	clientWs, client := newRealtimeSocketPair(t)
	targetWs, upstream := newRealtimeSocketPair(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
	c.Set("group", "default")
	c.Set("id", 5)
	c.Set("username", "alice")
	c.Set("token_id", 9)
	c.Set("token_name", "ci")
	c.Set(common.RequestIdKey, "req-1")
	requestplugin.StartRealtime(c)
	info := &relaycommon.RelayInfo{
		OriginModelName: "rt-model",
		RelayFormat:     types.RelayFormatOpenAIRealtime,
		RelayMode:       relayconstant.RelayModeRealtime,
		UsingGroup:      "default",
		StartTime:       time.Now(),
		ClientWs:        clientWs,
		TargetWs:        targetWs,
		UsePrice:        true,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: 7, ChannelType: 1, UpstreamModelName: "rt-upstream"},
	}
	info.PriceData.ModelPrice = 0.002
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	result := make(chan *types.NewAPIError, 1)
	go func() {
		apiErr, _ := OpenaiRealtimeHandler(c, info)
		result <- apiErr
	}()

	// The ingress patch of a session.update reaches the upstream.
	require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"session.update","session":{"instructions":"keep the secret","voice":"alloy"}}`)))
	assert.JSONEq(t, `{"type":"session.update","session":{"instructions":"keep the [hidden]","voice":"alloy"}}`, readRealtimeEvent(t, upstream).Raw)

	// The reply check masks the text before the client gets it.
	for _, event := range []string{
		`{"type":"response.created","response":{"id":"resp_1"}}`,
		`{"type":"response.text.delta","response_id":"resp_1","item_id":"item_1","output_index":0,"content_index":0,"delta":"a bad "}`,
		`{"type":"response.text.delta","response_id":"resp_1","item_id":"item_1","output_index":0,"content_index":0,"delta":"word"}`,
		`{"type":"response.text.done","response_id":"resp_1","item_id":"item_1","output_index":0,"content_index":0,"text":"a bad word"}`,
		`{"type":"response.done","response":{"id":"resp_1","status":"completed","output":[{"id":"item_1","type":"message","role":"assistant","content":[{"type":"text","text":"a bad word"}]}],"usage":{"total_tokens":30,"input_tokens":20,"output_tokens":10}}}`,
	} {
		require.NoError(t, upstream.WriteMessage(websocket.TextMessage, []byte(event)))
	}
	var text strings.Builder
	for {
		event := readRealtimeEvent(t, client)
		assert.NotContains(t, event.Raw, "bad")
		if event.Get("type").Str == "response.done" {
			assert.Equal(t, "a *** word", event.Get("response.output.0.content.0.text").Str)
			break
		}
		if event.Get("type").Str == "response.text.delta" {
			text.WriteString(event.Get("delta").Str)
		}
	}
	assert.Equal(t, "a *** word", text.String())

	require.NoError(t, client.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")))
	select {
	case apiErr := <-result:
		assert.Nil(t, apiErr)
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not end")
	}
	require.Len(t, info.RequestPluginRecord, 2)
	assert.Equal(t, "ingress", info.RequestPluginRecord[0].Stage)
	assert.Equal(t, "reply", info.RequestPluginRecord[1].Stage)
	assert.Equal(t, 1, info.RequestPluginRecord[1].Masked)
}
