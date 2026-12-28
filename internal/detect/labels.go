package detect

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var exampleSetting = regexp.MustCompile(`^\$\{(?:[a-zA-Z0-9_.-]+:(?:dev|test|example|local)|(?:MYSQL|DB|REDIS)_PASSWORD:(?:root|123456))\}$`)

func ExampleSetting(s string) bool { return exampleSetting.MatchString(s) }

var readable = regexp.MustCompile(`^[\p{L}\p{M}\p{Nd} .,:;!?：。！？，、（）()/_-]+$`)
var labelShape = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}]|\p{L}.* +.*\p{L}`)
var headerLabel = regexp.MustCompile(`^X-[A-Za-z]{1,16}(?:-[A-Za-z]{1,16}){1,3}$`)
var secretLike = regexp.MustCompile(`[0-9]{6,}|[A-Za-z0-9+/=_-]{24,}`)

func ReviewableLabel(s string) bool {
	if len(s) > 384 || utf8.RuneCountInString(s) > 96 {
		return false
	}
	if headerLabel.MatchString(s) {
		return true
	}
	return readable.MatchString(s) && labelShape.MatchString(s) && !secretLike.MatchString(s)
}
func LabelHash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func (o Choices) LabelHashes() ([]string, error) {
	var out []string
	for _, v := range strings.Split(o.UILabels, "\n") {
		s := strings.TrimSpace(v)
		if s == "" {
			continue
		}
		if !ReviewableLabel(s) || len(out) >= 32 {
			return nil, fmt.Errorf("仅允许逐行填写已核对的界面文字，最多 32 条，每条不超过 96 字，请勿输入凭据")
		}
		out = append(out, LabelHash(s))
	}
	return out, nil
}
