package probe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// RESP2 is enough for these fixtures. Bound all server-controlled lengths.
func reply(r *bufio.Reader, depth int) ([]string, error) {
	bad := errors.New("invalid RESP")
	if depth > 2 {
		return nil, bad
	}
	b, e := r.ReadSlice('\n')
	if e != nil || len(b) < 3 || b[len(b)-2] != '\r' {
		return nil, bad
	}
	v := string(b[1 : len(b)-2])
	switch b[0] {
	case '+', ':':
		return []string{v}, nil
	case '-':
		return nil, errors.New("cache command rejected")
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < -1 || n > 1<<20 {
		return nil, bad
	}
	if n < 0 {
		return nil, nil
	}
	switch b[0] {
	case '$':
		data := make([]byte, n+2)
		if _, e = io.ReadFull(r, data); e != nil || string(data[n:]) != "\r\n" {
			return nil, bad
		}
		return []string{string(data[:n])}, nil
	case '*':
		if n > 5000 {
			return nil, bad
		}
		var all []string
		for range n {
			xs, e := reply(r, depth+1)
			if e != nil {
				return nil, e
			}
			all = append(all, xs...)
		}
		return all, nil
	}
	return nil, bad
}
func send(c net.Conn, r *bufio.Reader, cmd ...string) ([]string, error) {
	var msg strings.Builder
	fmt.Fprintf(&msg, "*%d\r\n", len(cmd))
	for _, s := range cmd {
		fmt.Fprintf(&msg, "$%d\r\n%s\r\n", len(s), s)
	}
	if _, e := io.WriteString(c, msg.String()); e != nil {
		return nil, e
	}
	return reply(r, 0)
}
func (i *instance) cache(auth bool, cmd ...string) ([]string, error) {
	c, e := net.DialTimeout("tcp4", local(i.cachePort), 650*time.Millisecond)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	r := bufio.NewReader(c)
	if auth {
		v, e := send(c, r, "AUTH", i.secret)
		if e != nil || len(v) != 1 || v[0] != "OK" {
			return nil, errors.New("CACHE_AUTH")
		}
	}
	return send(c, r, cmd...)
}
func (i *instance) expect(expected string, cmd ...string) bool {
	v, e := i.cache(true, cmd...)
	return e == nil && len(v) == 1 && v[0] == expected
}

const limiter = `local key = KEYS[1]
local count = tonumber(ARGV[1])
local time = tonumber(ARGV[2])
local current = redis.call('get', key)
if current and tonumber(current) > count then
 return tonumber(current)
end
current = redis.call('incr', key)
if tonumber(current) == 1 then
 redis.call('expire', key, time)
end
return tonumber(current)`

func (i *instance) startCache() (*child, error) {
	exe := i.cfg.Cache
	cmd := i.command(context.Background(), exe, "-")
	if i.cfg.Garnet {
		conf, e := i.write("garnet.conf", `{"Password":"`+i.secret+`"}`)
		if e != nil {
			return nil, e
		}
		cmd = i.command(context.Background(), exe, "--config-import-path", conf, "--bind", "127.0.0.1", "--port", strconv.Itoa(i.cachePort), "--auth", "Password", "--lua", "--memory", "64m", "--page", "1m", "--index", "8m", "-q")
	} else {
		cmd.Stdin = strings.NewReader(fmt.Sprintf("bind 127.0.0.1\nport %d\nrequirepass %s\nsave \"\"\nappendonly no\n", i.cachePort, i.secret))
	}
	p, e := start(cmd)
	if e != nil {
		return nil, e
	}
	if e = i.ready(p, "CACHE", 20*time.Second, func() bool { return i.expect("PONG", "PING") }); e != nil {
		p.stop()
		return nil, e
	}
	return p, nil
}
func (i *instance) checkCache() error {
	if _, e := i.cache(false, "GET", "p2a:ttl"); e == nil {
		return errors.New("CACHE_NO_AUTH 缓存接受了未认证读取")
	}
	if !i.expect("OK", "SET", "p2a:ttl", "demo", "EX", "2") || !i.expect("demo", "GET", "p2a:ttl") || !i.expect("p2a:ttl", "KEYS", "p2a:*") {
		return errors.New("CACHE_BASIC 读写或键名查询失败")
	}
	i.pass("缓存认证、读写与 KEYS")
	if !i.expect("1", "EVAL", limiter, "1", "p2a:limit", "5", "20") {
		return errors.New("CACHE_EVAL 限流脚本未通过")
	}
	sha, e := i.cache(true, "SCRIPT", "LOAD", limiter)
	if e != nil || len(sha) != 1 || !i.expect("2", "EVALSHA", sha[0], "1", "p2a:limit", "5", "20") {
		return errors.New("CACHE_EVALSHA 脚本缓存未通过")
	}
	i.pass("C2C 限流 Lua · EVAL / SCRIPT LOAD / EVALSHA")
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		if i.expect("-2", "TTL", "p2a:ttl") && i.expect("2", "GET", "p2a:limit") {
			i.pass("TTL 到期与限流计数")
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("CACHE_TTL 过期测试失败")
}
