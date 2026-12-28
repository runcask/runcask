package audit

import "testing"

func TestUIStrings(t *testing.T) {
	for _, tt := range []struct {
		name, line string
		block      bool
	}{
		{"app.js", "const labels={password:'请输入密码',token:'X-Token'}", false},
		{"app.js", "const labels={password:'请输入密码',token:'nonlabel'}", true},
		{"app.js", "const password='a!'", true},
		{".env", "NODE_ENV=production", false}, {"application.yml", "active: prod", true},
		{"config.json", `{"spring.profiles.active":"prod"}`, true},
		{"application.yml", "password: ${DB_PASSWORD:dev}", false},
		{"application.yml", "password: ${DB_PASSWORD:nonexample}", true},
	} {
		var r Report
		if e := r.text(t.Context(), tt.name, []byte(tt.line)); e != nil || (r.Blocked > 0) != tt.block || len(r.Findings) == 0 {
			t.Fatal(tt.name, r, e)
		}
	}
}
