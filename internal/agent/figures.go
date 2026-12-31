package agent

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/shopspring/decimal"

	"github.com/1ncarnati0n/PBai_backEnd/internal/domain"
)

// Fact is one figure the server computed. The model cites its ID; the server
// writes the value into the answer.
type Fact struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Value  string `json:"value"`
	Amount bool   `json:"amount" doc:"An amount of money: its value was not sent to the model"`
	Source string `json:"source" doc:"Where it comes from"`
	AsOf   string `json:"asOf" doc:"Korean day; may be empty"`
	Period string `json:"period" doc:"The day it holds for, or from~to with the sample size; empty when it has none"`
	Unit   string `json:"unit" doc:"Such as %, %·연율 or 원"`
	Basis  string `json:"basis" doc:"The records and the version of the rules it was computed from"`
	tagged bool   // a citation must repeat the period and the unit
}

// mark is how the model must cite the fact. The basis is left out: the ID
// already settles it, and it names records that have no reason to go out.
func (x Fact) mark() string {
	if !x.tagged {
		return "[[" + x.ID + "]]"
	}
	period, unit := x.Period, x.Unit
	if period == "" {
		period = "기간 없음"
	}
	if unit == "" {
		unit = "단위 없음"
	}
	return "[[" + x.ID + "|" + period + "|" + unit + "]]"
}

// Segment is a piece of an answer.
type Segment struct {
	Kind string `json:"kind" enum:"text,fact,example,removed,withheld" doc:"fact: the server's figure. example: a made-up one, marked so. removed: a figure without evidence stood here. withheld: a whole sentence whose citation does not match; text says why"`
	Text string `json:"text" doc:"Empty when removed"`
	Fact string `json:"fact" doc:"Id of the fact; empty for other kinds"`
}

// facts are the figures of one run.
type facts struct {
	list  []Fact
	known map[string]bool // figures inside names and the question, which may be repeated
}

func newFacts() *facts { return &facts{known: map[string]bool{}} }

func (f *facts) add(x Fact) string {
	x.ID = "F" + strconv.Itoa(len(f.list)+1)
	if x.Unit == "" {
		x.Unit = unitOf(x.Value)
	}
	f.list = append(f.list, x)
	return x.ID
}

// unitOf is what follows the digits of a value: 원 of 3,000만 원.
func unitOf(value string) string {
	i := strings.LastIndexFunc(value, unicode.IsDigit)
	if i >= 0 {
		_, n := utf8.DecodeRuneInString(value[i:])
		i += n
	}
	rest := value[max(i, 0):]
	if rest == "일" { // days, not the numeral
		return rest
	}
	return unitName(strings.TrimLeft(rest, " 일이삼사오육륙칠팔구십백천만억조"))
}

func unitName(s string) string {
	switch s = strings.ToUpper(s); s {
	case "％", "퍼센트", "프로":
		return "%"
	case "%P", "%포인트", "퍼센트포인트", "포인트":
		return "%p"
	case "불", "USD", "$":
		return "달러"
	case "KRW", "₩", "￦":
		return "원"
	}
	return s
}

func (f *facts) get(id string) (Fact, bool) {
	i := slices.IndexFunc(f.list, func(x Fact) bool { return x.ID == id })
	if i < 0 {
		return Fact{}, false
	}
	return f.list[i], true
}

func (f *facts) mark(id string) string {
	x, _ := f.get(id)
	return x.mark()
}

const (
	digits  = `\p{Nd}+(?:[.,]\p{Nd}+)*`
	large   = `(?:천만|백만|십만|천억|백억|십억|조|억|만|천|백)`
	amount  = digits + `(?:\s*` + large + `(?:\s*` + digits + `)?)*`
	spelled = `[일이삼사오육륙칠팔구십백천만억조]`
	money   = `(?:[₩$€¥￦＄]\s*` + amount + `)` +
		`|(?:` + amount + `\s*(?:원|달러|불|유로|엔|KRW|USD|won|dollars?))` +
		`|(?:` + digits + `\s*` + large + `(?:\s*` + digits + `\s*` + large + `?)*)` +
		`|(?:` + spelled + `{2,}\s?(?:원|달러))|(?:[십백천만억조]\s?(?:원|달러))` +
		`|(?:\p{Nd}{1,3}(?:,\p{Nd}{3})+(?:\.\p{Nd}+)?)`
	rate = `(?:[-+−]?` + digits + `\s*(?:%p|%|％|퍼센트|프로|포인트|배|bp))|(?:` + spelled + `+\s?퍼센트)`
	bare = `(?:\p{Nd}+\.\p{Nd}+)|(?:\p{Nd}{5,})`
)

var (
	moneyRE   = regexp.MustCompile(`(?i)` + money)
	figureRE  = regexp.MustCompile(`(?i)` + money + `|` + rate + `|` + bare)
	refRE     = regexp.MustCompile(`\[\[\s*(?:예:([^\[\]]{1,40})|(F\p{Nd}+)\s*(?:\|[^\[\]]*)?)\s*\]\]`)
	afterRE   = regexp.MustCompile(`(?i)^(?:\s*(?:%p|%포인트|%|％)|퍼센트포인트|퍼센트|프로|포인트|달러|유로|USD|KRW|원|불|엔|배)`)
	endRE     = regexp.MustCompile(`[.!?。]+(\s+)|(\n+)`)
	bracketRE = regexp.MustCompile(`\[\[[^\[\]]*\]\]`)
	surelyRE  = regexp.MustCompile(`[,.]|\p{Nd}{5,}`)
	longRE    = regexp.MustCompile(`\p{Nd}{5,}`)
	roundRE   = regexp.MustCompile(`^(?:1[0,]*)?[\s십백천만억조]*(?:원|달러)$`)
	dateRE    = regexp.MustCompile(`^\p{Nd}{4}-\p{Nd}{2}(?:-\p{Nd}{2})?$`)
	// Runs of digits as long as an account or a phone number, and mail addresses.
	secretRE = regexp.MustCompile(`\p{Nd}[\p{Nd}\-]{6,}\p{Nd}|[\w.+-]+@[\w-]+\.[\w.-]+`)
)

// Words that begin with a unit, by what follows it: 백테스트, 조건, 엔비디아, 배당.
var notUnit = map[string]string{"백": "테", "조": "건합정", "만": "큼", "억": "제", "천": "천", "엔": "비", "불": "안", "배": "당", "원": "칙", "프로": "그필"}

// find gives the figures in s, leaving out words that only look like one.
func find(re *regexp.Regexp, s string) [][]int {
	return slices.DeleteFunc(re.FindAllStringIndex(s, -1), func(m []int) bool {
		x := s[m[0]:m[1]]
		if roundRE.MatchString(x) && strings.HasPrefix(strings.TrimLeft(s[m[1]:], " "), "단위") { // 만 원 단위: what to round to
			return true
		}
		before, _ := utf8.DecodeLastRuneInString(s[:m[0]])
		after, _ := utf8.DecodeRuneInString(s[m[1]:])
		if !strings.ContainsFunc(x, unicode.IsDigit) { // 하지만 원칙은, 만일 원하면
			return unicode.Is(unicode.Hangul, before) && !strings.ContainsRune("수몇", before) ||
				strings.HasSuffix(x, "원") && strings.ContainsRune("하했래칙인화금리천본유형활", after) && after != utf8.RuneError
		}
		if surelyRE.MatchString(x) {
			return false
		}
		for unit, next := range notUnit {
			if strings.HasSuffix(x, unit) && after != utf8.RuneError && strings.ContainsRune(next, after) {
				return true
			}
		}
		return false
	})
}

func replace(re *regexp.Regexp, s string, by func(string) string) string {
	var b strings.Builder
	at := 0
	for _, m := range find(re, s) {
		b.WriteString(s[at:m[0]] + by(s[m[0]:m[1]]))
		at = m[1]
	}
	return b.String() + s[at:]
}

// same writes a figure so that spacing and signs do not tell two apart.
func same(s string) string {
	return strings.NewReplacer(" ", "", "−", "-", "％", "%", "퍼센트", "%", "프로", "%", "+", "").Replace(s)
}

// allow lets the model repeat the figures in s, a text it was given as it is.
func (f *facts) allow(s string) {
	for _, x := range find(figureRE, s) {
		f.known[same(s[x[0]:x[1]])] = true
	}
}

// quote turns every figure of one of the server's own sentences into a fact,
// so that it can be cited, and hides the amounts.
func (f *facts) quote(from Fact, s string) string {
	return replace(figureRE, s, func(x string) string {
		hide := moneyRE.MatchString(x)
		from.Value, from.Amount = strings.TrimSpace(x), hide
		mark := f.mark(f.add(from))
		if hide {
			return mark
		}
		return fmt.Sprintf("%s(= %s)", mark, from.Value)
	})
}

// clean prepares what the user typed: amounts become facts, and what could
// identify them is taken out.
func (f *facts) clean(s, name string) string {
	s = strings.NewReplacer("[[", "[", "]]", "]").Replace(s)
	hide := func(x string) string {
		return "[[" + f.add(Fact{Label: "질문에 쓴 금액", Value: strings.TrimSpace(x), Amount: true, Source: "질문"}) + "]]"
	}
	s = replace(moneyRE, s, hide)
	s = secretRE.ReplaceAllStringFunc(s, func(x string) string {
		if dateRE.MatchString(x) {
			return x
		}
		return "(가린 정보)"
	})
	s = longRE.ReplaceAllStringFunc(s, hide) // an amount without its unit, most likely
	if name = strings.TrimSpace(name); len([]rune(name)) > 1 {
		s = strings.ReplaceAll(s, name, "(이름)")
	}
	f.allow(bracketRE.ReplaceAllString(s, " "))
	return s
}

// mismatch stands in for a sentence whose citation differs from the fact (ARCHITECTURE §9-5).
const mismatch = "인용한 숫자의 기간 · 단위 · 기준이 계산 결과와 다릅니다"

// check takes an answer apart. Figures come only from facts, from examples the
// model marked as such, or from the question; any other is removed and listed.
// A sentence that cites a fact with another period, unit or sign is withheld whole.
func (f *facts) check(answer string) (out []Segment, wrong []string) {
	add := func(s Segment) {
		if n := len(out); s.Kind == "text" && n > 0 && out[n-1].Kind == "text" {
			out[n-1].Text += s.Text
			return
		}
		out = append(out, s)
	}
	sentence := func(s string) {
		segments, removed, differs := f.sentence(s)
		wrong = append(wrong, removed...)
		if len(differs) > 0 {
			wrong = append(wrong, differs...)
			segments = []Segment{{Kind: "withheld", Text: mismatch}}
		}
		for _, x := range segments {
			add(x)
		}
	}
	at := 0
	for _, m := range endRE.FindAllStringSubmatchIndex(answer, -1) {
		space := max(m[2], m[4])
		sentence(answer[at:space])
		add(Segment{Kind: "text", Text: answer[space:m[1]]})
		at = m[1]
	}
	sentence(answer[at:])
	return out, wrong
}

// around looks at what stands right before and after a citation. skip is the
// length of a unit the value has already; ok is false when a sign, a currency
// or a unit there would turn the value into another one.
func (x Fact) around(before, after string) (skip int, ok bool) {
	sign, n := utf8.DecodeLastRuneInString(before)
	switch {
	case strings.ContainsRune("-−–", sign):
		prev, _ := utf8.DecodeLastRuneInString(before[:len(before)-n])
		if prev == utf8.RuneError || !unicode.IsLetter(prev) && !unicode.IsDigit(prev) && prev != ']' { // else a range or a hyphen
			return 0, false
		}
	case sign == '+' && strings.HasPrefix(x.Value, "−"):
		return 0, false
	case strings.ContainsRune("$＄₩￦€¥", sign) && x.Unit != "" && unitName(string(sign)) != x.Unit:
		return 0, false
	}
	found := afterRE.FindString(after)
	unit := unitName(strings.TrimSpace(found))
	if unit == "" {
		return 0, true
	}
	last, _ := utf8.DecodeLastRuneInString(found)
	next, _ := utf8.DecodeRuneInString(after[len(found):])
	if unicode.Is(unicode.Hangul, last) && unicode.Is(unicode.Hangul, next) && !strings.ContainsRune("입이가은는을를로와과도만의에인였", next) {
		return 0, true // 배당, 원칙: a word, not a unit
	}
	own, _, _ := strings.Cut(x.Unit, "·")
	if own == "" { // the user typed an amount without one
		return 0, true
	}
	return len(found), own == unit
}

func (f *facts) sentence(answer string) (out []Segment, removed, differs []string) {
	add := func(s Segment) {
		if s.Kind == "text" {
			if s.Text == "" {
				return
			}
			if n := len(out); n > 0 && out[n-1].Kind == "text" {
				out[n-1].Text += s.Text
				return
			}
		}
		out = append(out, s)
	}
	plain := func(s string) {
		at := 0
		for _, m := range find(figureRE, s) {
			if f.known[same(s[m[0]:m[1]])] {
				continue
			}
			add(Segment{Kind: "text", Text: s[at:m[0]]})
			add(Segment{Kind: "removed"})
			removed = append(removed, s[m[0]:m[1]])
			at = m[1]
		}
		add(Segment{Kind: "text", Text: s[at:]})
	}
	at := 0
	for _, m := range bracketRE.FindAllStringIndex(answer, -1) {
		before, ref := answer[at:m[0]], answer[m[0]:m[1]]
		plain(before)
		at = m[1]
		g := refRE.FindStringSubmatch(ref)
		if g == nil {
			add(Segment{Kind: "removed"})
			removed = append(removed, ref)
			continue
		}
		if g[1] != "" {
			add(Segment{Kind: "example", Text: strings.TrimSpace(g[1])})
			continue
		}
		x, ok := f.get(g[2])
		if !ok {
			add(Segment{Kind: "removed"})
			removed = append(removed, ref)
			continue
		}
		skip, ok := x.around(before, answer[at:])
		if !ok || strings.Join(strings.Fields(ref), "") != strings.Join(strings.Fields(x.mark()), "") {
			differs = append(differs, ref+"(맞는 인용은 "+x.mark()+", 앞뒤에 부호나 다른 단위를 붙이지 않음)")
		}
		add(Segment{Kind: "fact", Text: x.Value, Fact: x.ID})
		at += skip
	}
	plain(answer[at:])
	return out, removed, differs
}

// plainText is an answer as a later question of the conversation shows it to
// the model: amounts stay hidden.
func plainText(answer []Segment, cited []Fact) string {
	var b strings.Builder
	for _, s := range answer {
		switch s.Kind {
		case "removed":
			b.WriteString("(근거 없는 숫자)")
		case "withheld":
			b.WriteString("(보류한 문장)")
		case "fact":
			if i := slices.IndexFunc(cited, func(x Fact) bool { return x.ID == s.Fact }); i < 0 || cited[i].Amount {
				b.WriteString("(금액)")
				continue
			}
			b.WriteString(s.Text)
		default:
			b.WriteString(s.Text)
		}
	}
	return b.String()
}

func signed(d decimal.Decimal) string { return strings.Replace(d.Round(2).String(), "-", "−", 1) }

func won(d decimal.Decimal) string {
	s := d.Round(0).Abs().String()
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if d.Round(0).IsNegative() {
		s = "−" + s
	}
	return s + "원"
}

func price(d decimal.Decimal, c domain.Currency) string {
	if c == domain.USD {
		return signed(d) + "달러"
	}
	return won(d)
}
