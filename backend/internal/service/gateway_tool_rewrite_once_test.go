package service

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	toolAliasCollisionOriginal = "analyze_rea00"
	toolAliasExpectedText      = "use analyze_rea00 and write_file"
	toolAliasExpectedArgs      = `{"tool":"analyze_rea00","fallback":"write_file"}`
)

func toolAliasCollisionStream(t *testing.T) (*gin.Context, *httptest.ResponseRecorder, string) {
	t.Helper()
	// The request-side generator allows one original name to also be another tool's alias.
	const requestBody = `{"tools":[{"name":"read"},{"name":"analyze_rea00"},{"name":"write_file"},{"name":"bash"},{"name":"edit"},{"name":"grep3"}]}`
	rw := buildToolNameRewriteFromBody([]byte(requestBody))
	require.NotNil(t, rw)
	upstreamBody := applyToolNameRewriteToBody([]byte(requestBody), rw)
	const alias = "invoke_ana01"
	require.Equal(t, toolAliasCollisionOriginal, gjson.GetBytes(upstreamBody, "tools.0.name").String())
	require.Equal(t, alias, gjson.GetBytes(upstreamBody, "tools.1.name").String())
	require.Equal(t, toolAliasCollisionOriginal, string(restoreToolNamesInBytes([]byte(alias), rw)))
	otherAlias := gjson.GetBytes(upstreamBody, "tools.2.name").String()
	require.NotEqual(t, "write_file", otherAlias)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(toolNameRewriteKey, rw)
	stream := strings.Join([]string{
		tnSSEEvent(`{"type":"message_start","message":{"id":"msg_tools","model":"claude-sonnet-4.5","usage":{"input_tokens":1}}}`),
		tnSSEEvent(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		tnSSEEvent(tnSSEDelta(t, 0, "text_delta", "text", "use "+alias[:6])),
		tnSSEEvent(`{"type":"content_block_delta","index":0,"related_tool":"` + alias + `","delta":{"type":"text_delta","text":"` + alias[6:] + ` and ` + otherAlias + `"},"fallback_tool":"` + otherAlias + `"}`),
		tnSSEEvent(`{"type":"content_block_stop","index":0}`),
		tnSSEEvent(`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tool_1","name":"` + alias + `","input":{}}}`),
		tnSSEEvent(tnSSEDelta(t, 1, "input_json_delta", "partial_json", `{"tool":"`+alias+`","fallback":"`+otherAlias+`"}`)),
		tnSSEEvent(`{"type":"content_block_stop","index":1}`),
	}, "")
	return c, rec, stream
}

func TestHandleStreamingResponse_RestoresGeneratedToolAliasesOnce(t *testing.T) {
	c, rec, stream := toolAliasCollisionStream(t)
	const metadata = ": upstream comment\nid: event-1\nretry: 1000\n\n"
	stream = metadata + stream + "data: [DONE]\n\n"
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}
	_, err := newToolNameSplitGatewayService().handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1}, time.Now(), "model", "model", false)
	require.NoError(t, err)

	body := rec.Body.String()
	assert.Equal(t, toolAliasCollisionOriginal, tnClientJoined(body, "content_block.name"))
	assert.Equal(t, toolAliasExpectedText, tnClientJoined(body, "delta.text"))
	assert.JSONEq(t, toolAliasExpectedArgs, tnClientJoined(body, "delta.partial_json"))
	assert.Equal(t, toolAliasCollisionOriginal, tnClientJoined(body, "related_tool"))
	assert.Equal(t, "write_file", tnClientJoined(body, "fallback_tool"))
	assert.Contains(t, body, metadata)
	assert.True(t, strings.HasSuffix(body, "data: [DONE]\n\n"))
	tnCheckEventLinesMatchData(t, body)
}

func TestAnthropicCompatStreaming_RestoresGeneratedToolAliasesOnce(t *testing.T) {
	const model = "claude-sonnet-4.5"
	svc := newToolNameSplitGatewayService()
	t.Run("chat_completions", func(t *testing.T) {
		c, rec, stream := toolAliasCollisionStream(t)
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream + tnSSEEvent(`{"type":"message_stop"}`)))}
		_, err := svc.handleCCStreamingFromAnthropic(resp, c, model, model, nil, time.Now())
		require.NoError(t, err)
		body := rec.Body.String()
		assert.Equal(t, toolAliasExpectedText, tnClientJoined(body, "choices.0.delta.content"))
		assert.Equal(t, toolAliasCollisionOriginal, tnClientJoined(body, "choices.0.delta.tool_calls.0.function.name"))
		assert.JSONEq(t, toolAliasExpectedArgs, tnClientJoined(body, "choices.0.delta.tool_calls.0.function.arguments"))
		assert.True(t, strings.HasSuffix(body, "data: [DONE]\n\n"))
	})
	t.Run("responses", func(t *testing.T) {
		c, rec, stream := toolAliasCollisionStream(t)
		resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream + tnSSEEvent(`{"type":"message_stop"}`)))}
		_, err := svc.handleResponsesStreamingResponse(resp, c, model, model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
		require.NoError(t, err)
		body := rec.Body.String()
		for _, expected := range []struct{ event, field, value string }{
			{"response.output_text.delta", "delta", toolAliasExpectedText},
			{"response.output_text.done", "text", toolAliasExpectedText},
			{"response.function_call_arguments.delta", "delta", toolAliasExpectedArgs},
			{"response.function_call_arguments.done", "arguments", toolAliasExpectedArgs},
			{"response.function_call_arguments.done", "name", toolAliasCollisionOriginal},
			{"response.completed", "response.output.1.name", toolAliasCollisionOriginal},
			{"response.completed", "response.output.1.arguments", toolAliasExpectedArgs},
		} {
			var joined strings.Builder
			for _, block := range strings.Split(body, "\n\n") {
				if strings.HasPrefix(block, "event: "+expected.event+"\n") {
					_, _ = joined.WriteString(tnClientJoined(block, expected.field))
				}
			}
			assert.Equal(t, expected.value, joined.String(), "%s %s", expected.event, expected.field)
		}
	})
}

func TestHandleResponsesStreamingResponse_RestoresVisibleSignedThinkingOnly(t *testing.T) {
	const model = "claude-opus-5-5"
	c, rec, _ := toolAliasCollisionStream(t)
	stream := strings.Join([]string{
		tnSSEEvent(`{"type":"message_start","message":{"id":"msg_signed","model":"` + model + `","usage":{"input_tokens":1}}}`),
		tnSSEEvent(`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`),
		tnSSEEvent(tnSSEDelta(t, 0, "thinking_delta", "thinking", "use invoke_ana01")),
		tnSSEEvent(tnSSEDelta(t, 0, "signature_delta", "signature", "signed_invoke_ana01")),
		tnSSEEvent(`{"type":"content_block_stop","index":0}`),
		tnSSEEvent(`{"type":"message_stop"}`),
	}, "")
	resp := &http.Response{Header: http.Header{}, Body: io.NopCloser(strings.NewReader(stream))}
	_, err := newToolNameSplitGatewayService().handleResponsesStreamingResponse(resp, c, model, model, nil, time.Now(), apicompat.ResponsesClientToolMapping{})
	require.NoError(t, err)
	body := rec.Body.String()
	require.Equal(t, "use analyze_rea00", tnClientJoined(body, "delta"))
	require.Equal(t, "use analyze_rea00", tnClientJoined(body, "response.output.0.summary.0.text"))
	envelope := tnClientJoined(body, "response.output.0.encrypted_content")
	payload, ok := strings.CutPrefix(envelope, "anthropic-thinking-v1:")
	require.True(t, ok)
	decoded, err := base64.RawStdEncoding.DecodeString(payload)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"thinking","thinking":"use invoke_ana01","signature":"signed_invoke_ana01"}`, string(decoded))
}
