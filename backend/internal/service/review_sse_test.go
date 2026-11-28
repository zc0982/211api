package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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

// jsonEscapeASCIIAt 把 s 第 i 个字节写成 JSON 的 \u00XX 转义，其余字节不变；s 须是无需转义的 ASCII。
// 转义序列在运行时拼出，源码里不写字面转义。
func jsonEscapeASCIIAt(s string, i int) string {
	return s[:i] + fmt.Sprintf("%cu%04x", 0x5c, s[i]) + s[i+1:]
}

// escapedTypeJSON 返回 type 值首字母写成 \u 转义的 JSON 字符串字面量（含引号）。
func escapedTypeJSON(eventType string) string {
	return `"` + jsonEscapeASCIIAt(eventType, 0) + `"`
}

// toolUseSSEBlock 描述上游的一个 tool_use 块：rawName 是 name 的 JSON 原文（不含引号）；
// escapeTypes 为 true 时，该块 start、delta、stop 的 type 与 content_block.type 也写成转义。
type toolUseSSEBlock struct {
	rawName     string
	escapeTypes bool
}

// toolUseSSE 拼出一段上游 SSE：每个块依次是 content_block_start、一个 input_json_delta
// （参数 {"path":"<index>.go"}）和 content_block_stop，最后以 tool_use 结束消息。
func toolUseSSE(t *testing.T, blocks []toolUseSSEBlock) string {
	t.Helper()
	parts := []string{tnSSEEvent(`{"type":"message_start","message":{"id":"msg_escaped","type":"message","role":"assistant","model":"claude-sonnet-4.5","content":[],"usage":{"input_tokens":1}}}`)}
	for i, block := range blocks {
		idx := strconv.Itoa(i)
		startType, blockType, stopType := `"content_block_start"`, `"tool_use"`, `"content_block_stop"`
		delta := tnSSEDelta(t, i, "input_json_delta", "partial_json", `{"path":"`+idx+`.go"}`)
		if block.escapeTypes {
			startType, blockType, stopType = escapedTypeJSON("content_block_start"), escapedTypeJSON("tool_use"), escapedTypeJSON("content_block_stop")
			escaped := strings.Replace(delta, `"type":"content_block_delta"`, `"type":`+escapedTypeJSON("content_block_delta"), 1)
			require.NotEqual(t, delta, escaped)
			delta = escaped
		}
		parts = append(parts,
			tnSSEEvent(`{"type":`+startType+`,"index":`+idx+`,"content_block":{"type":`+blockType+`,"id":"toolu_`+idx+`","name":"`+block.rawName+`","input":{}}}`),
			tnSSEEvent(delta),
			tnSSEEvent(`{"type":`+stopType+`,"index":`+idx+`}`),
		)
	}
	parts = append(parts,
		tnSSEEvent(`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`),
		tnSSEEvent(`{"type":"message_stop"}`),
	)
	return strings.Join(parts, "")
}

// rewriteFromDeclaration 按客户端真实的工具声明构造请求阶段的映射，并返回上游看到的工具名。
func rewriteFromDeclaration(t *testing.T, toolsBody string) (*ToolNameRewrite, []string) {
	t.Helper()
	rw := buildToolNameRewriteFromBody([]byte(toolsBody))
	upstreamBody := applyToolNameRewriteToBody([]byte(toolsBody), rw)
	var upstreamNames []string
	for _, name := range gjson.GetBytes(upstreamBody, "tools.#.name").Array() {
		upstreamNames = append(upstreamNames, name.String())
	}
	return rw, upstreamNames
}

// toolNameExits 是三个出口的名字，顺序固定。
var toolNameExits = []string{"native", "chat_completions", "responses"}

// runToolNameExit 用同一段上游 SSE 驱动一个出口，返回写给客户端的响应体。rw 为 nil 时与
// 生产一致，不在上下文登记映射。
func runToolNameExit(t *testing.T, exit string, rw *ToolNameRewrite, stream string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	const model = "claude-sonnet-4.5"
	svc := newToolNameSplitGatewayService()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	if rw != nil {
		c.Set(toolNameRewriteKey, rw)
	}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}
	var err error
	switch exit {
	case "native":
		_, err = svc.handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1}, time.Now(), model, model, false)
	case "chat_completions":
		_, err = svc.handleCCStreamingFromAnthropic(resp, c, model, model, nil, time.Now())
	case "responses":
		_, err = svc.handleResponsesStreamingResponse(resp, c, model, model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	default:
		t.Fatalf("unknown exit %q", exit)
	}
	require.NoError(t, err)
	return rec.Body.String()
}

// requireExitToolNames 断言一个出口的工具声明和最终输出里的工具名依次为 want，参数按块对应。
func requireExitToolNames(t *testing.T, exit, body string, want []string) {
	t.Helper()
	var args []string
	for i := range want {
		args = append(args, `{"path":"`+strconv.Itoa(i)+`.go"}`)
	}
	switch exit {
	case "native":
		require.Equal(t, want, escapedSSEValues(body, "content_block_start", "content_block.name"), "tool declaration")
		require.Equal(t, strings.Join(args, ""), strings.Join(escapedSSEValues(body, "content_block_delta", "delta.partial_json"), ""))
		require.Len(t, escapedSSEValues(body, "content_block_stop", "type"), len(want))
		tnCheckEventLinesMatchData(t, body)
	case "chat_completions":
		require.Equal(t, want, escapedSSEValues(body, "", "choices.0.delta.tool_calls.0.function.name"), "tool declaration")
		require.Equal(t, strings.Join(args, ""), strings.Join(escapedSSEValues(body, "", "choices.0.delta.tool_calls.0.function.arguments"), ""))
		require.Equal(t, []string{"tool_calls"}, escapedSSEValues(body, "", "choices.0.finish_reason"))
		require.True(t, strings.HasSuffix(body, "data: [DONE]\n\n"))
	case "responses":
		require.Equal(t, want, escapedSSEValues(body, "response.output_item.added", "item.name"), "tool declaration")
		require.Equal(t, want, escapedSSEValues(body, "response.output_item.done", "item.name"))
		require.Equal(t, want, escapedSSEValues(body, "response.completed", "response.output.#.name"), "final output")
		require.Equal(t, args, escapedSSEValues(body, "response.completed", "response.output.#.arguments"))
	}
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
// 不论原文是普通写法还是转义写法都没有漏出。
func requireNoToolAliasInDecodedSSE(t *testing.T, body, alias string) {
	t.Helper()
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
		require.NotContains(t, string(canonical), alias, "alias leaked in %s", data)
	}
}

// escapedToolNameBlocks 让同一个别名依次以普通写法、name 首字母转义、type 与 name 都转义
// 三种形式出现。
func escapedToolNameBlocks() []toolUseSSEBlock {
	return []toolUseSSEBlock{
		{rawName: escapedToolNameAlias},
		{rawName: jsonEscapeASCIIAt(escapedToolNameAlias, 0)},
		{rawName: jsonEscapeASCIIAt(escapedToolNameAlias, 0), escapeTypes: true},
	}
}

func escapedToolNameRewrite(t *testing.T) *ToolNameRewrite {
	t.Helper()
	rw, upstreamNames := rewriteFromDeclaration(t, escapedToolNameToolsBody)
	require.NotNil(t, rw)
	require.Equal(t, escapedToolNameAlias, upstreamNames[1], "upstream must only see the alias")
	var decoded string
	require.NoError(t, json.Unmarshal([]byte(`"`+jsonEscapeASCIIAt(escapedToolNameAlias, 0)+`"`), &decoded))
	require.Equal(t, escapedToolNameAlias, decoded)
	return rw
}

// 镜南第二轮复审的复现：content_block_start.content_block.name 的部分 ASCII 用 \u 转义时，
// 两个协议转换出口也必须把别名还原成真名；第三轮补上 type 也转义的写法。
func TestIndependentCompatEscapedToolNameRestored(t *testing.T) {
	rw := escapedToolNameRewrite(t)
	stream := toolUseSSE(t, escapedToolNameBlocks())
	want := []string{escapedToolNameReal, escapedToolNameReal, escapedToolNameReal}
	for _, exit := range []string{"chat_completions", "responses"} {
		t.Run(exit, func(t *testing.T) {
			body := runToolNameExit(t, exit, rw, stream)
			requireExitToolNames(t, exit, body, want)
			requireNoToolAliasInDecodedSSE(t, body, escapedToolNameAlias)
		})
	}
}

// 原生出口原样转发上游字节：转义写法的别名也必须改写成真名，其余事件保持原样。
func TestNativeEscapedToolNameRestored(t *testing.T) {
	rw := escapedToolNameRewrite(t)
	body := runToolNameExit(t, "native", rw, toolUseSSE(t, escapedToolNameBlocks()))
	requireExitToolNames(t, "native", body, []string{escapedToolNameReal, escapedToolNameReal, escapedToolNameReal})
	require.Equal(t, []string{"toolu_0", "toolu_1", "toolu_2"}, escapedSSEValues(body, "content_block_start", "content_block.id"))
	requireNoToolAliasInDecodedSSE(t, body, escapedToolNameAlias)
}

// 结构化 name 只还原本请求实际发给上游的别名。客户端原样声明 cc_ses_list 时没有映射，
// 上游回传的 cc_ses_list 不论写法都不能改成未声明的 session_list；客户端声明 session_list
// 时静态前缀别名 cc_ses_list 已登记，三种写法都还原。两份映射都从真实工具声明构造。
func TestStructuredToolNameOnlyRestoresDeclaredAliases(t *testing.T) {
	const upstreamName = "cc_ses_list"
	blocks := []toolUseSSEBlock{
		{rawName: upstreamName},
		{rawName: jsonEscapeASCIIAt(upstreamName, 0)},
		{rawName: jsonEscapeASCIIAt(upstreamName, 0), escapeTypes: true},
	}
	for _, tc := range []struct {
		name, toolsBody, want string
	}{
		{"undeclared_static_alias", `{"tools":[{"name":"cc_ses_list","input_schema":{}}]}`, "cc_ses_list"},
		{"declared_static_alias", `{"tools":[{"name":"session_list","input_schema":{}}]}`, "session_list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rw, upstreamNames := rewriteFromDeclaration(t, tc.toolsBody)
			require.Equal(t, []string{upstreamName}, upstreamNames)
			if tc.want == upstreamName {
				require.Nil(t, rw, "nothing was renamed, so the request has no mapping")
			} else {
				require.Equal(t, upstreamName, rw.Forward[tc.want])
			}
			stream := toolUseSSE(t, blocks)
			for _, exit := range toolNameExits {
				t.Run(exit, func(t *testing.T) {
					requireExitToolNames(t, exit, runToolNameExit(t, exit, rw, stream), []string{tc.want, tc.want, tc.want})
				})
			}
		})
	}
}

// 真名恰好是另一个工具的别名时，转义写法的别名也只按值映射一次：
// invoke_ana01 → analyze_rea00，不能再被当成 read 的别名改成 read。
func TestEscapedToolUseNameMappedOnce(t *testing.T) {
	rw := buildToolNameRewriteFromBody([]byte(`{"tools":[{"name":"read"},{"name":"analyze_rea00"},{"name":"write_file"},{"name":"bash"},{"name":"edit"},{"name":"grep3"}]}`))
	require.NotNil(t, rw)
	require.Equal(t, "invoke_ana01", rw.Forward["analyze_rea00"])
	require.Equal(t, "analyze_rea00", rw.Forward["read"])
	r := newToolNameStreamRestorer(rw)

	for _, tc := range []struct{ eventType, rawName string }{
		{`"content_block_start"`, "invoke_ana01"},
		{`"content_block_start"`, jsonEscapeASCIIAt("invoke_ana01", 0)},
		{`"content_block_start"`, jsonEscapeASCIIAt("invoke_ana01", len("invoke"))},
		{escapedTypeJSON("content_block_start"), jsonEscapeASCIIAt("invoke_ana01", 0)},
	} {
		ev := `{"type":` + tc.eventType + `,"index":2,"content_block":{"type":"tool_use","id":"toolu_` + rw.Forward["write_file"] + `","name":"` + tc.rawName + `","input":{}}}`
		var out [2][]byte
		n := r.restoreEvent([]byte(ev), &out)
		require.Equal(t, 1, n, ev)
		require.True(t, json.Valid(out[0]), "%s", out[0])
		require.Equal(t, "analyze_rea00", gjson.GetBytes(out[0], "content_block.name").String(), ev)
		// 名字以外的字段照旧走普通映射。
		require.Equal(t, "toolu_write_file", gjson.GetBytes(out[0], "content_block.id").String(), ev)
		require.Equal(t, int64(2), gjson.GetBytes(out[0], "index").Int())
	}

	// 上游发出的 analyze_rea00 是 read 的别名：转义写法同样只映射一次，得到 read。
	direct := `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"` + jsonEscapeASCIIAt("analyze_rea00", 0) + `","input":{}}}`
	var out [2][]byte
	require.Equal(t, 1, r.restoreEvent([]byte(direct), &out))
	require.Equal(t, "read", gjson.GetBytes(out[0], "content_block.name").String())
}

// 没有登记的名字、非 tool_use 块保持原字节；没有映射时也一样。
func TestStructuredToolNameUnmappedKeepsBytes(t *testing.T) {
	var nilRestorer *toolNameStreamRestorer
	for _, ev := range []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"` + jsonEscapeASCIIAt("cc_ses_list", 0) + `","input":{}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"cc_sess_list","input":{}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t","name":"` + jsonEscapeASCIIAt("web_fetch", 0) + `","input":{}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"t","name":"` + jsonEscapeASCIIAt("web_search", 0) + `","input":{}}}`,
	} {
		for _, r := range []*toolNameStreamRestorer{nilRestorer, newToolNameStreamRestorer(tnDynamicRewrite(t))} {
			var out [2][]byte
			require.Equal(t, 1, r.restoreEvent([]byte(ev), &out))
			require.Equal(t, ev, string(out[0]))
		}
	}
}

// delta 与 stop 的 type 写成转义时也要按解码后的 type 处理：被切开的假名照样拼回并只还原
// 一次，块尾扣住的字节在 stop 之前补发。
func TestToolNameStreamRestorer_EscapedEventTypes(t *testing.T) {
	rw := tnDynamicRewrite(t)
	escapeType := func(ev string) string {
		eventType := gjson.Get(ev, "type").String()
		escaped := strings.Replace(ev, `"type":"`+eventType+`"`, `"type":`+escapedTypeJSON(eventType), 1)
		require.NotEqual(t, ev, escaped)
		return escaped
	}
	stop := escapeType(tnStopJSON(0))
	up := []string{
		escapeType(string(tnDeltaJSON(t, 0, "text_delta", "text", "use "+toolNameSplitFake[:6]))),
		escapeType(string(tnDeltaJSON(t, 0, "text_delta", "text", toolNameSplitFake[6:]+" and "+toolNameSplitFake[:4]))),
		stop,
	}
	emitted := tnEmitted(rw, up)
	require.NotEmpty(t, emitted)
	require.Equal(t, stop, emitted[len(emitted)-1], "held bytes must be emitted before the stop")
	var joined strings.Builder
	for _, ev := range emitted[:len(emitted)-1] {
		require.Equal(t, "content_block_delta", gjson.Get(ev, "type").String())
		_, _ = joined.WriteString(tnPayloadOf([]byte(ev)))
	}
	require.Equal(t, "use read and "+toolNameSplitFake[:4], joined.String())
}
