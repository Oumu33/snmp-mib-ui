package configgen

// contentface_test.go —— snmp auth version 归一化（缺口①活验跟进修4）：生成器写
// version: 2（YAML 整数），元数据记 v2c（枚举串）；不归一化则一切 snmp edited
// 草稿都被误拦 edit_face_mismatch（订单 580 跟进修实锤 v274）。

import "testing"

const faceSnmpV2c = `auths:
  cred_23:
    version: 2
    community: cred://23
modules:
  if_mib:
    walk:
      - 1.3.6.1.2.1.2.2
  system_poll:
    walk:
      - 1.3.6.1.2.1.1
`

func TestExtractSnmpYmlFaceNormalizesVersion(t *testing.T) {
	face, err := ExtractContentFace("snmp_yml", faceSnmpV2c)
	if err != nil {
		t.Fatal(err)
	}
	if len(face.Auths) != 1 || face.Auths[0].Name != "cred_23" {
		t.Fatalf("auth 面须含 cred_23，实得 %+v", face.Auths)
	}
	if face.Auths[0].Version != "v2c" {
		t.Fatalf("version: 2 须归一化为 v2c，实得 %q", face.Auths[0].Version)
	}
	if face.Auths[0].CommunityRef != "cred://23" {
		t.Fatalf("community 引用须原样，实得 %q", face.Auths[0].CommunityRef)
	}
	// 与生成元数据逐项对上＝无 mismatch（v274 当时被误拦的用例）。
	mis := FaceMismatches(face, []string{"if_mib", "system_poll"},
		[]AuthFace{{Name: "cred_23", Version: "v2c", CommunityRef: "cred://23"}})
	if len(mis) != 0 {
		t.Fatalf("内容与元数据一致时须零 mismatch，实得 %v", mis)
	}
}

func TestFaceMismatchesStillBlocksRealCredentialChange(t *testing.T) {
	face, err := ExtractContentFace("snmp_yml", faceSnmpV2c)
	if err != nil {
		t.Fatal(err)
	}
	// 凭据引用真变了仍须拦（归一化只修拼法、不降门禁）。
	mis := FaceMismatches(face, []string{"if_mib", "system_poll"},
		[]AuthFace{{Name: "cred_23", Version: "v2c", CommunityRef: "cred://99"}})
	if len(mis) == 0 {
		t.Fatal("community 引用真变时仍须报 mismatch")
	}
}

func TestNormalizeSnmpVersion(t *testing.T) {
	cases := map[any]string{
		2: "v2c", 3: "v3", int64(2): "v2c", float64(3): "v3",
		"2": "v2c", "3": "v3", "v2c": "v2c", "v3": "v3", "": "",
	}
	for in, want := range cases {
		if got := normalizeSnmpVersion(in); got != want {
			t.Errorf("normalizeSnmpVersion(%v) = %q, want %q", in, got, want)
		}
	}
}
