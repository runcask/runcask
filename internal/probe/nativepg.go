package probe

// The portable PostgreSQL 17 distribution contains the server but not psql.
// Implement only the loopback bootstrap protocol used by the managed instance:
// v3 startup with SCRAM-SHA-256 and simple SQL queries. Never pass a seed file
// through a shell or a client command interpreter.
import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	byteorder "encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	errPGFrame = errors.New("PostgreSQL 返回了无效的协议消息")
	errPGAuth  = errors.New("PostgreSQL 本机身份验证失败")
	pgState    = regexp.MustCompile("^[A-Z0-9]{5}$")
)

type pgSession struct{ net.Conn }

func (p pgSession) send(tag byte, data string) error {
	if len(data) > 256<<20 {
		return errors.New("PostgreSQL 脚本过大")
	}
	var h []byte
	if tag != 0 {
		h = append(h, tag)
	}
	h = byteorder.BigEndian.AppendUint32(h, uint32(len(data)+4))
	if _, err := p.Write(h); err != nil || len(data) == 0 {
		return err
	}
	_, err := io.WriteString(p, data)
	return err
}

func (p pgSession) read() (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(p, h[:]); err != nil {
		return 0, nil, err
	}
	n := byteorder.BigEndian.Uint32(h[1:])
	if n < 4 || n > 16<<20 {
		return 0, nil, errPGFrame
	}
	body := make([]byte, n-4)
	if _, err := io.ReadFull(p, body); err != nil {
		return 0, nil, err
	}
	if h[0] == 'E' {
		// Messages, hints and queries can contain user data. Only report SQLSTATE.
		for _, field := range bytes.Split(body, []byte{0}) {
			if len(field) == 6 && field[0] == 'C' && pgState.Match(field[1:]) {
				return 0, nil, fmt.Errorf("SQLState %s", field[1:])
			}
		}
		return 0, nil, errors.New("PostgreSQL 执行失败")
	}
	return h[0], body, nil
}

func (p pgSession) auth(code uint32) (string, error) {
	tag, b, err := p.read()
	if err != nil {
		return "", err
	}
	if tag != 'R' || len(b) < 4 || byteorder.BigEndian.Uint32(b) != code {
		return "", errPGAuth
	}
	return string(b[4:]), nil
}

// Only Runcask-generated ASCII secrets are used here (RFC 5802 / RFC 7677).
func pgSCRAM(pass, nonce, challenge string) (response, verifier string, err error) {
	fields := strings.Split(challenge, ",")
	if len(fields) != 3 || !strings.HasPrefix(fields[0], "r="+nonce) || len(fields[0]) <= len(nonce)+2 ||
		!strings.HasPrefix(fields[1], "s=") || !strings.HasPrefix(fields[2], "i=") {
		return "", "", errPGAuth
	}
	salt, e := base64.StdEncoding.DecodeString(fields[1][2:])
	if e != nil || len(salt) < 16 || len(salt) > 1024 {
		return "", "", errPGAuth
	}
	iters, e := strconv.Atoi(fields[2][2:])
	if e != nil || iters < 4096 || iters > 1000000 {
		return "", "", errPGAuth
	}
	salted, e := pbkdf2.Key(sha256.New, pass, salt, iters, sha256.Size)
	if e != nil {
		return "", "", errPGAuth
	}
	mac := func(key []byte, msg string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(msg))
		return h.Sum(nil)
	}
	final := "c=biws," + fields[0]
	msg := "n=,r=" + nonce + "," + challenge + "," + final
	proof := mac(salted, "Client Key")
	stored := sha256.Sum256(proof)
	sig := mac(stored[:], msg)
	for n := range proof {
		proof[n] ^= sig[n]
	}
	server := mac(mac(salted, "Server Key"), msg)
	return final + ",p=" + base64.StdEncoding.EncodeToString(proof), "v=" + base64.StdEncoding.EncodeToString(server), nil
}

func (p pgSession) login(user, pass, db string) error {
	startup := "\x00\x03\x00\x00user\x00" + user + "\x00database\x00" + db + "\x00client_encoding\x00UTF8\x00\x00"
	if err := p.send(0, startup); err != nil {
		return err
	}
	offer, err := p.auth(10)
	if err != nil {
		return err
	}
	if !strings.Contains("\x00"+offer, "\x00SCRAM-SHA-256\x00") {
		return errPGAuth
	}
	var b [18]byte
	if _, err = rand.Read(b[:]); err != nil {
		return err
	}
	nonce := base64.StdEncoding.EncodeToString(b[:])
	first := "n,,n=,r=" + nonce
	if err = p.send('p', "SCRAM-SHA-256\x00"+string(byteorder.BigEndian.AppendUint32(nil, uint32(len(first))))+first); err != nil {
		return err
	}
	challenge, err := p.auth(11)
	if err != nil {
		return err
	}
	proof, want, err := pgSCRAM(pass, nonce, challenge)
	if err != nil {
		return err
	}
	if err = p.send('p', proof); err != nil {
		return err
	}
	got, err := p.auth(12)
	if err != nil {
		return err
	}
	if !hmac.Equal([]byte(got), []byte(want)) {
		return errPGAuth
	}
	if _, err = p.auth(0); err != nil {
		return err
	}
	_, err = p.ready(false)
	return err
}

func (p pgSession) ready(collect bool) ([]string, error) {
	var names []string
	for {
		tag, b, err := p.read()
		if err != nil {
			return nil, err
		}
		switch tag {
		case 'Z':
			if len(b) != 1 || b[0] != 'I' {
				return nil, errors.New("PostgreSQL 脚本包含未结束的事务")
			}
			return names, nil
		case 'D':
			if collect {
				if len(b) < 6 || byteorder.BigEndian.Uint16(b) != 1 || byteorder.BigEndian.Uint32(b[2:]) != uint32(len(b)-6) {
					return nil, errPGFrame
				}
				names = append(names, string(b[6:]))
			}
		case 'C', 'I', 'N', 'S', 'K', 'T', 'A':
			// Completion, empty query, notice, session metadata or row description.
		case 'G', 'H', 'W':
			return nil, errors.New("请将 COPY 数据流转换为 INSERT 后导入")
		default:
			return nil, errPGFrame
		}
	}
}

func (p pgSession) query(sql string, collect bool) ([]string, error) {
	if strings.IndexByte(sql, 0) >= 0 {
		return nil, errors.New("PostgreSQL 脚本包含空字符")
	}
	if err := p.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return nil, err
	}
	if err := p.send('Q', sql+"\x00"); err != nil {
		return nil, err
	}
	return p.ready(collect)
}

func (i *instance) withPG(user, pass, db string, fn func(pgSession) error) error {
	dial := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dial.DialContext(i.ctx, "tcp4", local(i.port))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(i.ctx, func() { _ = conn.Close() })
	defer stop()
	if err = conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	p := pgSession{conn}
	if err = p.login(user, pass, db); err == nil {
		err = fn(p)
		if err == nil {
			_ = p.send('X', "")
		}
	}
	if i.ctx.Err() != nil {
		return i.ctx.Err()
	}
	return err
}
