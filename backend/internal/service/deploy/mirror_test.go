package deploy

import "testing"

func TestNormalizeMirrorPrefix(t *testing.T) {
	ok := map[string]string{
		"":                          "",
		"mirror.local:5000":         "mirror.local:5000",
		"https://hub.example.com/":  "hub.example.com",
		"http://192.0.2.10:5000": "192.0.2.10:5000",
		" example.com/dockerhub ":   "example.com/dockerhub",
	}
	for in, want := range ok {
		got, err := NormalizeMirrorPrefix(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeMirrorPrefix(%q) = %q, %v；期望 %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"a b", "a;rm -rf", "a|b", "-x", "a$b", "a`b", "a'b", `a"b`, "a\\b", "http://", "a b/c"} {
		if _, err := NormalizeMirrorPrefix(bad); err == nil {
			t.Fatalf("NormalizeMirrorPrefix(%q) 应拒绝", bad)
		}
	}
}

func TestMirrorRepoRef(t *testing.T) {
	cases := map[string]string{
		"victoriametrics/vmagent":        "m.local:5000/victoriametrics/vmagent",
		"docker.io/library/redis:6.2":    "m.local:5000/library/redis",
		"mysql:8":                        "m.local:5000/mysql",
		"ghcr.io/org/img:v1":             "m.local:5000/org/img",
		"localhost:5000/x/y":             "m.local:5000/x/y",
		"flashcatcloud/categraf:v0.5.24": "m.local:5000/flashcatcloud/categraf",
	}
	for in, want := range cases {
		if got := mirrorRepoRef("m.local:5000", in); got != want {
			t.Fatalf("mirrorRepoRef(%q) = %q；期望 %q", in, got, want)
		}
	}
}

func TestRepoDigestsContainDigest(t *testing.T) {
	rd := `["mirror.local:5000/victoriametrics/vmagent@sha256:abc123","docker.io/victoriametrics/vmagent@sha256:abc123"]`
	if !repoDigestsContainDigest(rd, "abc123") {
		t.Fatal("应命中锁定 digest")
	}
	if repoDigestsContainDigest(rd, "def456") {
		t.Fatal("不相干 digest 不许命中")
	}
	if repoDigestsContainDigest("", "abc123") {
		t.Fatal("空 RepoDigests 不许命中")
	}
}
