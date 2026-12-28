package audit

import (
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"testing"
)

func TestReviewedLabels(t *testing.T) {
	root := t.TempDir()
	label := "请重新填写通行口令"
	hash := detect.LabelHash(label)
	for _, tt := range []struct {
		line    string
		blocked bool
	}{
		{"password:'旧密码',password:'请输入原密码',token:'x-access-token'", false},
		{"password:'新密码',password:'登录密码',password:'Password is required',token:'Invalid token'", false},
		{"token:'" + label + "'", false}, {"token:'" + label + "',apiKey:'" + label + "'", true},
		{"const password='" + label + "'", true}, {"token:'other'", true}, {"password:'123456'", true},
		{"password:'${DB_PASSWORD:local}'", false}, {"password:'${MYSQL_PASSWORD:root}'", false}, {"password:'${REDIS_PASSWORD:123456}'", false},
		{"password:'${DB_PASSWORD:actual}'", true}, {"token:'password',secret:'password'", true},
	} {
		if e := os.WriteFile(filepath.Join(root, "app.js"), []byte(tt.line), 0600); e != nil {
			t.Fatal(e)
		}
		r, e := Scan(t.Context(), root, true, hash)
		if e != nil || (r.Blocked > 0) != tt.blocked || len(r.Findings) == 0 {
			t.Fatal(tt.line, r, e)
		}
	}
}
