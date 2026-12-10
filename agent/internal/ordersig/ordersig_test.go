// ordersig_test.go —— Agent 侧订单包验签单测（缺口清单 A-3 剩余面）。
// 钉死：canonical JSON 定版规则与平台侧字节级一致（后端真实签名算法产出的钉版向量随仓校验）、
// 六字段绑定键在位（签名合法但缺键仍拒收）、逐字段篡改必失效、未知字段前向兼容（11.6）、
// 签名格式闸、公钥解析与指纹同式。
package ordersig

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// 后端钉版向量（backend/internal/service/agentorders 真实 SignPackage 产出；固定 seed 固定包，
// 由开发期临时取数件导出后固化于此——跨实现字节级兼容的永久回归钉，向量本身为公开材料非凭据）。
const (
	vecPubB64    = "AFYXvhlRum8g8jGNXdU1FTki4qmJFU1hMRbMiq416HM="
	vecFinger    = "74a747c6872d6b27"
	vecSigB64    = "aNN29vfATKARwDaMjFm3yG7SyZaXVAnccBussS8m+801G9TC6T9jqfh09WfUAw9ZfJA71g9We/nZgNXdw5mHDA=="
	vecPayloadSX = "1ce6dfec5771b693827a4c3dff5084e0ad044a7bf817066c257bb6c7b2b262b4"
	vecCanonical = `{"a":"值","m":{"a":[3,true,null],"b":2},"z":1}`
	vecPkgJSON   = `{"order_schema":1,"order_id":"ao-vec-1","order_type":"deploy","host_id":7,"plan_hash":"sha256:vec0000000000000000000000000000000000000000000000000000000000","manifest_version":3,"target_version":"1.4.2","content_hash":"sha256:cf5b1d2e","issued_at":"2026-11-06T00:00:00Z","expires_at":"2026-11-07T00:00:00Z","execution_token":{"token_id":"tok-h7-e1","epoch":1},"steps":[{"step_id":"s1","action":"write_file","path":"/opt/app/conf/app.ini","content_b64":"a2V5PXZhbHVlCg==","mode":"0640"},{"step_id":"s2","action":"service_action","unit":"app.service","op":"restart"},{"step_id":"s3","action":"sleep","seconds":30}],"signature":"` + vecSigB64 + `"}`
)

// testSeed 本地测试密钥（单测自签用；固定值可复现，非凭据）。
var testSeed = [...]byte{0x9d, 0x61, 0xb1, 0x9d, 0xef, 0xfd, 0x5a, 0x60, 0xba, 0x84, 0x4a, 0xf4, 0x92, 0xec, 0x2c, 0xc4, 0x44, 0x49, 0xc5, 0x69, 0x7b, 0x32, 0x69, 0x19, 0x70, 0x3b, 0xac, 0x03, 0x1c, 0xae, 0x7f, 0x60}

func vecPub(t *testing.T) ed25519.PublicKey {
	t.Helper()
	pub, err := ParsePubKey(vecPubB64)
	if err != nil {
		t.Fatalf("向量公钥解析: %v", err)
	}
	return pub
}

func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	return ed25519.NewKeyFromSeed(testSeed[:])
}

// resign 对原始包 map 施加变更后以本地测试密钥重签（构造「签名合法但形状违规」的对照包）。
func resign(t *testing.T, priv ed25519.PrivateKey, mutate func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(vecPkgJSON), &m); err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(m)
	}
	delete(m, "signature")
	var buf bytes.Buffer
	if err := writeCanonical(&buf, m); err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, buf.Bytes())
	m["signature"] = base64.StdEncoding.EncodeToString(sig)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCanonicalJSONRules(t *testing.T) {
	m := map[string]any{"z": json.Number("1"), "a": "值", "m": map[string]any{"b": json.Number("2"), "a": []any{json.Number("3"), true, nil}}}
	c, err := CanonicalJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(c) != vecCanonical {
		t.Fatalf("canonical 与平台侧向量不一致:\n得 %s\n期 %s", c, vecCanonical)
	}
	if strings.Contains(string(c), ", ") || strings.Contains(string(c), "\n") {
		t.Fatalf("canonical 禁空白: %s", c)
	}
}

func TestVerifyBackendReferenceVector(t *testing.T) {
	pkg, err := Verify(vecPub(t), []byte(vecPkgJSON))
	if err != nil {
		t.Fatalf("后端真实签名包应验签通过: %v", err)
	}
	if pkg.OrderID != "ao-vec-1" || pkg.HostID != 7 || pkg.ExecutionToken.Epoch != 1 || len(pkg.Steps) != 3 {
		t.Fatalf("类型化取值不符: %+v", pkg)
	}
	payload, err := PayloadOf([]byte(vecPkgJSON))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	if got := hex.EncodeToString(sum[:]); got != vecPayloadSX {
		t.Fatalf("载荷 sha256 与平台侧不符:\n得 %s\n期 %s", got, vecPayloadSX)
	}
	if Fingerprint(vecPub(t)) != vecFinger {
		t.Fatalf("指纹与平台侧同式不符: %s", Fingerprint(vecPub(t)))
	}
}

func TestVerifyTamperPerField(t *testing.T) {
	// 逐字段篡改必失效（SPEC 11.7「改任何一字段签名即失效」）。
	tampers := map[string]func(m map[string]any){
		"order_id":       func(m map[string]any) { m["order_id"] = "ao-vec-2" },
		"host_id":        func(m map[string]any) { m["host_id"] = json.Number("8") },
		"target_version": func(m map[string]any) { m["target_version"] = "9.9.9" },
		"content_hash":   func(m map[string]any) { m["content_hash"] = "sha256:deadbeef" },
		"expires_at":     func(m map[string]any) { m["expires_at"] = "2099-01-01T00:00:00Z" },
		"epoch":          func(m map[string]any) { m["execution_token"].(map[string]any)["epoch"] = json.Number("2") },
		"token_id":       func(m map[string]any) { m["execution_token"].(map[string]any)["token_id"] = "tok-h7-e9" },
		"steps":          func(m map[string]any) { m["steps"].([]any)[0].(map[string]any)["path"] = "/etc/shadow" },
		"order_schema":   func(m map[string]any) { m["order_schema"] = json.Number("2") },
		"plan_hash":      func(m map[string]any) { m["plan_hash"] = "sha256:evil" },
	}
	pub := vecPub(t)
	for name, mutate := range tampers {
		var m map[string]any
		if err := json.Unmarshal([]byte(vecPkgJSON), &m); err != nil {
			t.Fatal(err)
		}
		mutate(m)
		raw, _ := json.Marshal(m)
		if _, err := Verify(pub, raw); err == nil {
			t.Fatalf("篡改 %s 必须验签失败", name)
		} else if ve, ok := err.(*VerifyError); !ok || ve.Class != "verify_failed" {
			t.Fatalf("篡改 %s 失败类别应为 verify_failed: %v", name, err)
		}
	}
	// 签名本体被改 / 换钥。
	bad := strings.Replace(vecPkgJSON, vecSigB64[:8], "AAAAAA", 1)
	if _, err := Verify(pub, []byte(bad)); err == nil {
		t.Fatal("签名本体篡改必须失败")
	}
	other, err := ParsePubKey(base64.StdEncoding.EncodeToString([]byte(testSeed[:])))
	if err != nil {
		t.Fatal(err)
	}
	// other 是 32B 但非签名公钥（同长度异钥）。
	if _, err := Verify(other, []byte(vecPkgJSON)); err == nil {
		t.Fatal("异钥验签必须失败")
	}
}

func TestBindingSixKeysRequired(t *testing.T) {
	// 签名合法但缺任一绑定键 → binding 拒收（「不许只签哈希留其余字段裸奔」落码）。
	drops := map[string]func(m map[string]any){
		"order_id":       func(m map[string]any) { delete(m, "order_id") },
		"host_id":        func(m map[string]any) { delete(m, "host_id") },
		"target_version": func(m map[string]any) { delete(m, "target_version") },
		"content_hash":   func(m map[string]any) { delete(m, "content_hash") },
		"expires_at":     func(m map[string]any) { delete(m, "expires_at") },
		"exec_token":     func(m map[string]any) { delete(m, "execution_token") },
		"epoch":          func(m map[string]any) { delete(m["execution_token"].(map[string]any), "epoch") },
	}
	priv := testKey(t)
	for name, mutate := range drops {
		raw := resign(t, priv, mutate)
		_, err := Verify(vecPub(t), raw)
		if err == nil {
			t.Fatalf("缺 %s 的合法签名包必须被绑定校验拒收", name)
		}
		if ve, ok := err.(*VerifyError); !ok || ve.Class != "binding" {
			t.Fatalf("缺 %s 失败类别应为 binding: %v", name, err)
		}
	}
	// 非对象 execution_token。
	raw := resign(t, priv, func(m map[string]any) { m["execution_token"] = "tok" })
	if _, err := Verify(vecPub(t), raw); err == nil {
		t.Fatal("execution_token 非对象必须拒收")
	}
}

func TestForwardCompatUnknownField(t *testing.T) {
	priv := testKey(t)
	pub := priv.Public().(ed25519.PublicKey)
	// 平台未来新增字段随签名覆盖 → 旧 Agent 验签器照常通过（11.6 前向兼容；原文推导非结构体回组）。
	signed := resign(t, priv, func(m map[string]any) { m["future_field"] = "f1" })
	if _, err := Verify(pub, signed); err != nil {
		t.Fatalf("未知字段随签应通过: %v", err)
	}
	// 未知字段事后夹带（未入签）→ verify_failed。
	var m map[string]any
	if err := json.Unmarshal(signed, &m); err != nil {
		t.Fatal(err)
	}
	m["smuggled"] = "x"
	raw, _ := json.Marshal(m)
	if _, err := Verify(vecPub(t), raw); err == nil {
		t.Fatal("未入签的夹带字段必须验签失败")
	}
}

func TestSignatureFormatGate(t *testing.T) {
	pub := vecPub(t)
	cases := map[string]func(m map[string]any){
		"缺 signature 键":   func(m map[string]any) { delete(m, "signature") },
		"signature 空串":    func(m map[string]any) { m["signature"] = "" },
		"signature 非字符串":  func(m map[string]any) { m["signature"] = 12345 },
		"signature 非 b64": func(m map[string]any) { m["signature"] = "!!!!not-base64!!!!" },
		"signature 长度不足":  func(m map[string]any) { m["signature"] = base64.StdEncoding.EncodeToString(make([]byte, 32)) },
	}
	for name, mutate := range cases {
		var m map[string]any
		if err := json.Unmarshal([]byte(vecPkgJSON), &m); err != nil {
			t.Fatal(err)
		}
		mutate(m)
		raw, _ := json.Marshal(m)
		_, err := Verify(pub, raw)
		if err == nil {
			t.Fatalf("%s 必须拒收", name)
		}
		if ve, ok := err.(*VerifyError); !ok || ve.Class != "signature_format" {
			t.Fatalf("%s 类别应为 signature_format: %v", name, err)
		}
	}
}

func TestParseShapeGate(t *testing.T) {
	pub := vecPub(t)
	for _, raw := range []string{``, `null`, `[1,2]`, `{"order_id":`, `"str"`} {
		if _, err := Verify(pub, []byte(raw)); err == nil {
			t.Fatalf("畸形包 %q 必须拒收", raw)
		} else if ve, ok := err.(*VerifyError); !ok || ve.Class != "parse" {
			t.Fatalf("畸形包 %q 类别应为 parse: %v", raw, err)
		}
	}
}

func TestPayloadIndependentOfSignatureValue(t *testing.T) {
	a, err := PayloadOf([]byte(vecPkgJSON))
	if err != nil {
		t.Fatal(err)
	}
	noSig := strings.Replace(vecPkgJSON, `,"signature":"`+vecSigB64+`"`, "", 1)
	b, err := PayloadOf([]byte(noSig))
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) {
		t.Fatal("载荷应与 signature 字段值无关（键整体剔除）")
	}
}

func TestParsePubKeyAndFingerprint(t *testing.T) {
	if _, err := ParsePubKey("short="); err == nil {
		t.Fatal("非 32B 公钥必须拒收")
	}
	if _, err := ParsePubKey("!!!!"); err == nil {
		t.Fatal("非法 base64 必须拒收")
	}
	pub, err := ParsePubKey(base64.StdEncoding.EncodeToString([]byte(testSeed[:])))
	if err != nil {
		t.Fatal(err)
	}
	if len(pub) != 32 {
		t.Fatalf("公钥长度: %d", len(pub))
	}
	if Fingerprint(pub) == "" || len(Fingerprint(pub)) != 16 {
		t.Fatalf("指纹须 16 hex: %s", Fingerprint(pub))
	}
}
