package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Separate test-only JVM settings. No changes to the shipped configuration or accounts.
func (i *instance) tradeTestJava() (*child, error) {
	cfg := map[string]any{
		"trade.dispute-window-days": 0, "server.address": "127.0.0.1", "server.port": i.web,
		"spring.datasource.druid.master.url":      fmt.Sprintf("jdbc:mysql://127.0.0.1:%d/ry-vue?useUnicode=true&characterEncoding=utf8&useSSL=false&allowPublicKeyRetrieval=true&serverTimezone=Asia/Shanghai", i.port),
		"spring.datasource.druid.master.username": "p2a", "spring.datasource.druid.master.password": i.app,
		"spring.datasource.druid.slave.enabled": false, "spring.datasource.druid.statViewServlet.enabled": false,
		"spring.data.redis.host": "127.0.0.1", "spring.data.redis.port": i.cachePort, "spring.data.redis.password": i.secret,
		"ruoyi.profile": filepath.Join(i.dir, "uploads"), "token.secret": random(),
	}
	b, e := json.Marshal(cfg)
	if e != nil {
		return nil, e
	}
	cmd := i.command(context.Background(), binary(i.cfg.JavaHome, "java"), "-Duser.home="+i.dir, "-Djava.io.tmpdir="+i.dir, "-Djava.awt.headless=true", "-Xmx384m", "-jar", filepath.Join(i.cfg.Bundle, "app.jar"))
	cmd.Env = append(cmd.Env, "SPRING_APPLICATION_JSON="+string(b))
	p, e := start(cmd)
	if e != nil {
		return nil, e
	}
	e = i.ready(p, "JAVA", 65*time.Second, func() bool { r, e := i.get("/captchaImage"); return e == nil && r.Code == 200 && !r.CaptchaEnabled })
	if e != nil {
		p.stop()
		return nil, e
	}
	return p, nil
}
func TestTradeRoundTrip(t *testing.T) {
	if os.Getenv("P2A_TRADE") != "1" {
		t.Skip("requires local disposable C2C and htpasswd")
	}
	cfg := Config{Bundle: os.Getenv("P2A_FIXTURE"), JavaHome: os.Getenv("P2A_JAVA"), MySQLHome: os.Getenv("P2A_MYSQL"), Cache: os.Getenv("P2A_REDIS")}
	if os.Getenv("P2A_TRADE_CACHE") == "garnet" {
		cfg.Garnet = true
		cfg.Cache = os.Getenv("P2A_GARNET")
		cfg.Dotnet = os.Getenv("P2A_DOTNET")
	}
	root := filepath.Join(t.TempDir(), "交易 测试")
	pass := random()[:16]
	h := exec.Command("htpasswd", "-niBC", "10", "test")
	h.Stdin = strings.NewReader(pass + "\n")
	b, e := h.Output()
	if e != nil {
		t.Fatal(e)
	}
	_, hash, ok := strings.Cut(strings.TrimSpace(string(b)), ":")
	if !ok || len(hash) != 60 {
		t.Fatal("bcrypt fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	for _, phase := range []string{"trade", "restart"} {
		e = persist(ctx, cfg, root, func(s string) { t.Log(s) }, nil, func(i *instance) error {
			if phase == "trade" {
				_, err := i.admin("USE `ry-vue`; UPDATE sys_config SET config_value='false' WHERE config_key='sys.account.captchaEnabled';" +
					"INSERT INTO sys_user(user_id,user_name,nick_name,password) VALUES (93001,'qaseller','Test Seller','" + hash + "'),(93002,'qabuyer','Test Buyer','" + hash + "'),(93003,'qaoperator','Test Review','" + hash + "');" +
					"INSERT INTO sys_role(role_id, role_name,role_key,role_sort,status) VALUES(93001,'Test seller','qasell',9,'0'),(93003,'Test operator','qaops',10,'0');" +
					"INSERT INTO sys_user_role VALUES (93001,93001),(93002,2),(93003,93003);" +
					"INSERT INTO sys_role_menu SELECT 93001,menu_id FROM sys_menu WHERE perms IN ('trade:item:add','trade:item:edit','trade:item:remove');" +
					"INSERT INTO sys_role_menu SELECT 93003,menu_id FROM sys_menu WHERE perms IN ('trade:item:audit','trade:order:settle');")
				if err != nil {
					return err
				}
			}
			jar, e := i.tradeTestJava()
			if e != nil {
				return e
			}
			defer jar.stop()
			c := exec.CommandContext(ctx, "python3", "-B", "../../tools/trade_test.py", local(i.web), phase)
			c.Stdin = strings.NewReader(pass)
			c.Stdout = os.Stdout
			c.Stderr = os.Stderr
			if err := c.Run(); err != nil {
				return err
			}
			rows, err := i.admin("USE `ry-vue`; SELECT COUNT(*), SUM(escrow_flow.amount_cents), SUM(flow_type=10 AND escrow_flow.amount_cents=3900), SUM(flow_type=20 AND escrow_flow.amount_cents=-3900) FROM escrow_flow JOIN trade_order USING(order_no) WHERE buyer_id=93002 AND seller_id=93001; SELECT COUNT(*) FROM biz_evaluation WHERE from_user_id=93002 AND to_user_id=93001 AND rating=5;")
			if err != nil {
				return err
			}
			if strings.Join(strings.Fields(rows), ",") != "2,0,1,1,1" {
				return fmt.Errorf("unexpected escrow or evaluation counts")
			}
			return nil
		})
		if e != nil {
			t.Fatal(phase, e)
		}
	}
}
