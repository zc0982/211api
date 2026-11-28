package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// escapedToolNameToolsBody 让 buildDynamicToolMap 把 review_tool 映射成 invoke_rev01：
// 6 个工具触发动态映射，工具名与顺序固定种子。
const (
	escapedToolNameToolsBody = `{"tools":[{"name":"read"},{"name":"review_tool"},{"name":"write_file"},{"name":"bash"},{"name":"edit"},{"name":"grep6"}]}`
	escapedToolNameReal      = "review_tool"
	escapedToolNameAlias     = "invoke_rev01"
)

// escapedToolNameAliasRaw 是同一个别名在 JSON 里把首字母 i 写成 \u0069 的形式。
var escapedToolNameAliasRaw = jsonEscapeASCIIAt(escapedToolNameAlias, 0)

// jsonEscapeASCIIAt 把 s 第 i 个字节写成 JSON 的 \u00XX 转义，其余字节不变；s 须是无需转义的 ASCII。
// 转义序列在运行时拼出，源码里不写字面转义。
func jsonEscapeASCIIAt(s string, i int) string {
	return s[:i] + fmt.Sprintf("%cu%04x", 0x5c, s[i]) + s[i+1:]
}

// escapedToolNameStream 返回带映射的上下文和上游 SSE：同一个工具名在 index 0 用普通写法、
// 在 index 1 用 \u 转义写法各出现一次。
func escapedToolNameStream(t *testing.T) (*gin.Context, *httptest.ResponseRecorder, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rw := buildToolNameRewriteFromBody([]byte(escapedToolNameToolsBody))
	require.NotNil(t, rw)
	upstreamBody := applyToolNameRewriteToBody([]byte(escapedToolNameToolsBody), rw)
	require.Equal(t, escapedToolNameAlias, gjson.GetBytes(upstreamBody, "tools.1.name").String(), "upstream must only see the alias")
	var decoded string
	require.NoError(t, json.Unmarshal([]byte(`"`+escapedToolNameAliasRaw+`"`), &decoded))
	require.Equal(t, escapedToolNameAlias, decoded)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(toolNameRewriteKey, rw)
	stream := strings.Join([]string{
		tnSSEEvent(`{"type":"message_start","message":{"id":"msg_escaped","type":"message","role":"assistant","model":"claude-sonnet-4.5","content":[],"usage":{"input_tokens":1}}}`),
		tnSSEEvent(`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_plain","name":"` + escapedToolNameAlias + `","input":{}}}`),
		tnSSEEvent(tnSSEDelta(t, 0, "input_json_delta", "partial_json", `{"path":"a.go"}`)),
		tnSSEEvent(`{"type":"content_block_stop","index":0}`),
		tnSSEEvent(`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_escaped","name":"` + escapedToolNameAliasRaw + `","input":{}}}`),
		tnSSEEvent(tnSSEDelta(t, 1, "input_json_delta", "partial_json", `{"path":"b.go"}`)),
		tnSSEEvent(`{"type":"content_block_stop","index":1}`),
		tnSSEEvent(`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`),
		tnSSEEvent(`{"type":"message_stop"}`),
	}, "")
	return c, rec, stream
}

// escapedSSEValues 按出现顺序取出客户端 SSE 里 path 命中的全部字符串值（已 JSON 解码）。
// event 非空时只看该事件名的块。
func escapedSSEValues(body, event, path string) []string {
	var values []string
	for _, block := range strings.Split(body, "\n\n") {
		if event != "" && !strings.HasPrefix(block, "event: "+event+"\n") {
			continue
		}
		for _, line := range strings.Split(block, "\n") {
			rest, ok := strings.CutPrefix(line, "data:")
			if !ok {
				continue
			}
			data := strings.TrimSpace(rest)
			if !gjson.Valid(data) {
				continue
			}
			result := gjson.Get(data, path)
			if result.IsArray() {
				for _, v := range result.Array() {
					if v.Type == gjson.String {
						values = append(values, v.String())
					}
				}
			} else if result.Type == gjson.String {
				values = append(values, result.String())
			}
		}
	}
	return values
}

// requireNoToolAliasInDecodedSSE 把客户端收到的每个 data JSON 解码后重新编码，确认别名
// 不论原文是普通写法还是 \u 转义写法都没有漏出。
func requireNoToolAliasInDecodedSSE(t *testing.T, body string) {
	t.Helper()
	require.NotContains(t, body, escapedToolNameAliasRaw)
	for _, line := range strings.Split(body, "\n") {
		rest, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data := strings.TrimSpace(rest)
		if !gjson.Valid(data) {
			continue
		}
		var decoded any
		require.NoError(t, json.Unmarshal([]byte(data), &decoded))
		canonical, err := json.Marshal(decoded)
		require.NoError(t, err)
		require.NotContains(t, string(canonical), escapedToolNameAlias, "alias leaked in %s", data)
	}
}

// 镜南第二轮复审的复现：content_block_start.content_block.name 的部分 ASCII 用 \u 转义时，
// 两个协议转换出口也必须把别名还原成真名。
func TestIndependentCompatEscapedToolNameRestored(t *testing.T) {
	const model = "claude-sonnet-4.5"
	svc := newToolNameSplitGatewayService()
	want := []string{escapedToolNameReal, escapedToolNameReal}

	t.Run("chat_completions", func(t *testing.T) {
		c, rec, stream := escapedToolNameStream(t)
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}
		_, err := svc.handleCCStreamingFromAnthropic(resp, c, model, model, nil, time.Now())
		require.NoError(t, err)
		body := rec.Body.String()
		require.Equal(t, want, escapedSSEValues(body, "", "choices.0.delta.tool_calls.0.function.name"))
		require.Equal(t, `{"path":"a.go"}{"path":"b.go"}`, strings.Join(escapedSSEValues(body, "", "choices.0.delta.tool_calls.0.function.arguments"), ""))
		require.Equal(t, []string{"tool_calls"}, escapedSSEValues(body, "", "choices.0.finish_reason"))
		requireNoToolAliasInDecodedSSE(t, body)
		require.True(t, strings.HasSuffix(body, "data: [DONE]\n\n"))
	})

	t.Run("responses", func(t *testing.T) {
		c, rec, stream := escapedToolNameStream(t)
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}
		_, err := svc.handleResponsesStreamingResponse(resp, c, model, model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
		require.NoError(t, err)
		body := rec.Body.String()
		require.Equal(t, want, escapedSSEValues(body, "response.output_item.added", "item.name"))
		require.Equal(t, want, escapedSSEValues(body, "response.output_item.done", "item.name"))
		require.Equal(t, want, escapedSSEValues(body, "response.completed", "response.output.#.name"))
		require.Equal(t, []string{`{"path":"a.go"}`, `{"path":"b.go"}`}, escapedSSEValues(body, "response.completed", "response.output.#.arguments"))
		requireNoToolAliasInDecodedSSE(t, body)
	})
}

// 原生出口原样转发上游字节：转义写法的别名也必须改写成真名，其余事件保持原样。
func TestNativeEscapedToolNameRestored(t *testing.T) {
	c, rec, stream := escapedToolNameStream(t)
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}
	_, err := newToolNameSplitGatewayService().handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1}, time.Now(), "model", "model", false)
	require.NoError(t, err)
	body := rec.Body.String()
	require.Equal(t, []string{escapedToolNameReal, escapedToolNameReal}, escapedSSEValues(body, "content_block_start", "content_block.name"))
	require.Equal(t, []string{"toolu_plain", "toolu_escaped"}, escapedSSEValues(body, "content_block_start", "content_block.id"))
	require.Equal(t, `{"path":"a.go"}{"path":"b.go"}`, strings.Join(escapedSSEValues(body, "content_block_delta", "delta.partial_json"), ""))
	requireNoToolAliasInDecodedSSE(t, body)
	tnCheckEventLinesMatchData(t, body)
}

// 真名恰好是另一个工具的别名时，转义写法的别名也只按值映射一次：
// invoke_ana01 → analyze_rea00，不能再被当成 read 的别名改成 read。
func TestEscapedToolUseNameMappedOnce(t *testing.T) {
	rw := buildToolNameRewriteFromBody([]byte(`{"tools":[{"name":"read"},{"name":"analyze_rea00"},{"name":"write_file"},{"name":"bash"},{"name":"edit"},{"name":"grep3"}]}`))
	require.NotNil(t, rw)
	require.Equal(t, "invoke_ana01", rw.Forward["analyze_rea00"])
	require.Equal(t, "analyze_rea00", rw.Forward["read"])
	r := newToolNameStreamRestorer(rw)

	for _, raw := range []string{"invoke_ana01", jsonEscapeASCIIAt("invoke_ana01", 0), jsonEscapeASCIIAt("invoke_ana01", len("invoke"))} {
		ev := `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_` + rw.Forward["write_file"] + `","name":"` + raw + `","input":{}}}`
		var out [2][]byte
		n := r.restoreEvent([]byte(ev), &out)
		require.Equal(t, 1, n, raw)
		require.True(t, json.Valid(out[0]), "%s", out[0])
		require.Equal(t, "analyze_rea00", gjson.GetBytes(out[0], "content_block.name").String(), raw)
		// 名字以外的字段照旧走普通映射。
		require.Equal(t, "toolu_write_file", gjson.GetBytes(out[0], "content_block.id").String(), raw)
		require.Equal(t, int64(2), gjson.GetBytes(out[0], "index").Int())
	}

	// 上游发出的 analyze_rea00 是 read 的别名：转义写法同样只映射一次，得到 read。
	direct := `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"` + jsonEscapeASCIIAt("analyze_rea00", 0) + `","input":{}}}`
	var out [2][]byte
	require.Equal(t, 1, r.restoreEvent([]byte(direct), &out))
	require.Equal(t, "read", gjson.GetBytes(out[0], "content_block.name").String())
}

// 没有动态映射时静态假前缀也要按解码后的值还原：cc_ses_ 前缀转义写成 cc_ses_。
func TestEscapedStaticToolUseNameRestored(t *testing.T) {
	var nilRestorer *toolNameStreamRestorer
	ev := `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"` + jsonEscapeASCIIAt("cc_ses_list", 0) + `","input":{}}}`
	var out [2][]byte
	require.Equal(t, 1, nilRestorer.restoreEvent([]byte(ev), &out))
	require.Equal(t, "session_list", gjson.GetBytes(out[0], "content_block.name").String())

	// 非 tool_use 的块与无关的工具名不动名字字段。
	for _, untouched := range []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"` + jsonEscapeASCIIAt("web_fetch", 0) + `","input":{}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"t","name":"` + jsonEscapeASCIIAt("web_search", 0) + `","input":{}}}`,
	} {
		require.Equal(t, 1, nilRestorer.restoreEvent([]byte(untouched), &out))
		require.Equal(t, untouched, string(out[0]))
	}
}
