//go:build cgo

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// 宿主 v8 适配的契约钉：schema 协商上限、plugin.quiesce、错误信封
// http_status 透传、ResponseModel 被动行落库口径。

// TestMinSchemaV8Contract 锁定 schema 协商：v8 宿主（schema 6）下声明 6，
// 拿到管理响应原始 JSON 透传（宿主不再 HTML 转义）；旧宿主按宿主版本回；
// 宿主比插件新时声明自身上限 6（声明高于宿主会被宿主拒绝注册）。
func TestMinSchemaV8Contract(t *testing.T) {
	cases := map[uint32]uint32{
		0: 1, // 缺失按原始契约
		1: 1,
		2: 2,
		3: 3, // 旧宿主回归旧口径
		4: 4,
		5: 5,
		6: 6, // v8 宿主
		7: 6, // 未来宿主：声明自身上限
	}
	for host, want := range cases {
		if got := minSchema(host); got != want {
			t.Fatalf("minSchema(%d) = %d, 期望 %d", host, got, want)
		}
	}
}

// TestPluginQuiesceAccepted 锁定 quiesce 方法可用：v8 宿主热重载前会调用，
// 返回 unknown_method 会被容忍，但显式支持保持日志干净并为未来收口留钩子。
func TestPluginQuiesceAccepted(t *testing.T) {
	raw, err := dispatch("plugin.quiesce", []byte(`{}`))
	if err != nil {
		t.Fatalf("plugin.quiesce 返回错误: %v", err)
	}
	var env rpcEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("plugin.quiesce 应返回 ok 信封, ok=%v err=%v", env.OK, err)
	}
}

// TestEnvelopeErrorHTTPStatus 锁定错误信封的 v8 字段：http_status 随信封
// 序列化，宿主据此把插件层失败映射成真实 HTTP 状态码。
func TestEnvelopeErrorHTTPStatus(t *testing.T) {
	raw := errorEnvelopeStatus("service_unavailable", "插件尚未注册", http.StatusServiceUnavailable)
	var env rpcEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.OK || env.Error == nil {
		t.Fatalf("信封解码失败: ok=%v err=%v", env.OK, err)
	}
	if env.Error.Code != "service_unavailable" || env.Error.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("错误信封字段不符: %+v", env.Error)
	}
	// 不带状态码的旧形态不得输出 http_status 键（omitempty，与旧宿主兼容）。
	raw = errorEnvelope("plugin_error", "boom")
	if strings.Contains(string(raw), `"http_status"`) {
		t.Fatalf("默认错误信封不应携带状态码: %s", raw)
	}
}

// TestHandleManagementUnavailableStatus 锁定管理面未就绪时的错误信封：
// v8 宿主会把 http_status 透传给客户端，应为 503 而非默认 500。
func TestHandleManagementUnavailableStatus(t *testing.T) {
	runtimeState.Lock()
	oldAPI := runtimeState.api
	runtimeState.api = nil
	runtimeState.Unlock()
	t.Cleanup(func() {
		runtimeState.Lock()
		runtimeState.api = oldAPI
		runtimeState.Unlock()
	})

	raw, err := handleManagement([]byte(`{"method":"GET","path":"/x"}`))
	if err != nil {
		t.Fatalf("handleManagement 返回错误: %v", err)
	}
	var env rpcEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.OK || env.Error == nil {
		t.Fatalf("应返回错误信封: ok=%v err=%v", env.OK, err)
	}
	if env.Error.HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("service_unavailable 应携带 503, 得到 %d", env.Error.HTTPStatus)
	}
}

// TestPassiveUpstreamModelResponseModel 锁定 v8 UsageRecord.ResponseModel
// 的被动行落库口径：上游响应声明的真名优先于「Alias≠Model」推断，
// 与别名相同（直连）或缺失时退回旧推断。
func TestPassiveUpstreamModelResponseModel(t *testing.T) {
	// ResponseModel 优先。
	if got := passiveUpstreamModel(rpcUsageRecord{Alias: "alias/m1", Model: "m1", ResponseModel: "upstream/real"}); got != "upstream/real" {
		t.Fatalf("ResponseModel 应优先, 得到 %q", got)
	}
	// 直连（ResponseModel == Alias）落空串。
	if got := passiveUpstreamModel(rpcUsageRecord{Alias: "gpt-5", Model: "gpt-5", ResponseModel: "gpt-5"}); got != "" {
		t.Fatalf("直连行 upstream_model 应为空, 得到 %q", got)
	}
	// 缺失时退回旧推断。
	if got := passiveUpstreamModel(rpcUsageRecord{Alias: "alias/m1", Model: "m1"}); got != "m1" {
		t.Fatalf("缺失 ResponseModel 应退回 Alias≠Model 推断, 得到 %q", got)
	}
}

// TestSchema6RegistrationDeclaresV8 锁定注册协商链路：宿主发 6，
// 注册响应应原样声明 6（原始管理响应契约生效的前提）。
func TestSchema6RegistrationDeclaresV8(t *testing.T) {
	body := []byte(`{"schema_version":6,"config_yaml":""}`)
	inline, schema, err := decodeLifecycle(body)
	if err != nil {
		t.Fatalf("decodeLifecycle: %v", err)
	}
	if inline != "" {
		t.Fatalf("空配置不应产生内联 YAML: %q", inline)
	}
	if got := minSchema(schema); got != 6 {
		t.Fatalf("v8 宿主下应声明 schema 6, 得到 %d", got)
	}
}
