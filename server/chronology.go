package main

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type chronology struct {
	Year      int
	BirthYear int
	Concern   string
}

const beforeBirth = "这件事的年份早于您的出生年份"

// 地名位置出现亲属、接送或否定等字眼时，无法确定是本人的经历。
const unclearSubject = "我他她爸妈父母爷奶儿女孩孙哥弟姐妹接送带让没不"

var (
	timeNumber    = regexp.MustCompile(`[0-9〇零○一二两三四五六七八九十百千]+[年月日号岁]`)
	approximate   = regexp.MustCompile(`[一二两三四五六七八九]{2}`)
	chineseDigits = map[rune]int{'〇': 0, '零': 0, '○': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
)

// 仅供比对。忽略转写在数字前后加入的空格，只转换时间和年龄里的汉字数字，保留“一起”“三哥”等普通话语。
func normalizeNumbers(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		if r >= '０' && r <= '９' {
			return r - '０' + '0'
		}
		return r
	}, text)
	return timeNumber.ReplaceAllStringFunc(text, func(s string) string {
		runes := []rune(s)
		unit := runes[len(runes)-1]
		// “七八岁”“二三十岁”和“五六月”都是约数。
		if unit != '年' && approximate.MatchString(s) {
			return s
		}
		total, digits := 0, 0
		for _, r := range runes[:len(runes)-1] {
			switch r {
			case '十', '百', '千':
				factor := map[rune]int{'十': 10, '百': 100, '千': 1000}[r]
				total += max(1, digits) * factor
				digits = 0
			default:
				n, ok := chineseDigits[r]
				if !ok {
					n = int(r - '0')
				}
				digits = digits*10 + n
			}
		}
		return strconv.Itoa(total+digits) + string(unit)
	})
}

var (
	statedYear      = regexp.MustCompile(`\b([0-9]{4})年`)
	approximateYear = regexp.MustCompile(`[0-9]+年(?:左右|前后|代)`)
	uncertainYear   = regexp.MustCompile(`[0-9]{2,4}年[，,]?(?:还是|或是|或者|或)[0-9]{2,4}年`)
	// “我某年出生的父亲”和“孩子是我某年生的”都不能确定本人的出生年份。
	myBirth = regexp.MustCompile(
		`我(?:是|在|是在)?([0-9]{4})年(?:[0-9]+月(?:[0-9]+[日号])?)?(?:出生(?:在|于|后|了|我|的?(?:$|[，。,.！!]))|生人)` +
			`|我(?:出生于|出生在|生于|的出生年份是)([0-9]{4})年` +
			`|\b([0-9]{4})年[，,]?我出生(?:了|在|于|$|[，。,.！!])` +
			`|(?:^我|我是)([0-9]{4})年生的(?:$|[，。,.！!])`)
	calendarDate = regexp.MustCompile(`(?:([0-9]{4})年)?([0-9]{1,2})月(?:([0-9]{1,2})[日号])?`)
	myAge        = regexp.MustCompile(`(?:\b([0-9]{4})年[，,]?我|我(?:在?([0-9]{4})年[，,]?)?)(今年|现在|当年|那年|那时候|那时|当时)?(?:已经|才|刚满|刚|就|有|都|满)?([0-9]+)岁`)
	myActivity   = regexp.MustCompile(
		`(?:\b([0-9]{4})年[，,]?我|我(?:是?在?)([0-9]{4})年[，,]?)` +
			`(?:当时|那年|那时)?(?:就|才|已经)?(?:刚|开始|刚开始)?(?:(?:到|去|在)了?([\p{Han}]{0,5}?))?` +
			`(读书|上学|[上念读]了?的?(?:小学|中学|初中|高中|大学)|念书|毕业|参加工作|工作|上班|进厂|参军|当兵|退伍|结婚|退休)`)
	// 语音转写的“还记得我和谁去钓鱼吗”常常没有问号。提问和整理要用同一判断。
	questionLine = regexp.MustCompile(`[?？]|吗[。.!！]*$`)
	nonliteral   = regexp.MustCompile(`开玩笑|玩笑话|逗你|说笑|做梦|梦见|假如|如果|要是|希望|但愿|打算|准备|计划|将来|等到|等我|将会|会在|要在|要去|想在|想去|愿望|说错|记错|` + questionLine.String())
	pastEvent    = regexp.MustCompile(`那年|那时候|当年|当时|已经|曾经|(?:去|搬|参加|进厂|工作|上学|[上念读](?:小学|中学|大学)|参军|当兵|退伍|结婚|退休|毕业|考上|上|出生)了`)
	misheardYear = regexp.MustCompile(`阿[0-9]年[吧啊呀呢]?[，,]?(?:我|去|到|在|读|念|上|考|搬|毕业|参加)`)
)

func inspectChronology(text string, currentYear int, birthYear int) chronology {
	var c chronology
	text = normalizeNumbers(text)
	if uncertainYear.MatchString(text) {
		c.Concern = "年份还没想准"
		return c
	}
	if nonliteral.MatchString(text) {
		return c
	}
	// “老师好像是姓刘”不影响同一段里明确讲过的年份。
	text = approximateYear.ReplaceAllString(text, "，")
	if birth := myBirth.FindStringSubmatch(text); birth != nil {
		c.BirthYear, _ = strconv.Atoi(strings.Join(birth[1:], ""))
		c.Year = c.BirthYear
	}
	// 同时说了出生年和另一件事，优先取事情发生的年份。多件事不强配年份。
	for _, year := range statedYear.FindAllStringSubmatch(text, -1) {
		y, _ := strconv.Atoi(year[1])
		if y == c.BirthYear {
			continue
		}
		if c.Year != 0 && c.Year != c.BirthYear && c.Year != y {
			c.Year = 0
			break
		}
		c.Year = y
	}

	if misheardYear.MatchString(text) {
		c.Concern = "年份可能没听清"
		return c
	}
	if !strings.Contains(text, "农历") && !strings.Contains(text, "阴历") {
		for _, date := range calendarDate.FindAllStringSubmatch(text, -1) {
			y, _ := strconv.Atoi(date[1])
			m, _ := strconv.Atoi(date[2])
			d, _ := strconv.Atoi(date[3])
			// 没提年份时允许闰日。零年按公历推算也是闰年。
			if m < 1 || m > 12 || (date[3] != "" && time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC).Day() != d) {
				c.Concern = "月日对不上日历"
				return c
			}
		}
	}
	if c.BirthYear != 0 {
		birthYear = c.BirthYear
		if birthYear > currentYear || currentYear-birthYear > 130 {
			c.Concern = "出生年份与现在的年龄对不上"
			return c
		}
	}
	if c.Year > currentYear && pastEvent.MatchString(text) {
		c.Concern = "已发生的事说到了未来的年份"
		return c
	}
	// 只比较跟“我”连在一起的年份，不拿同段里家人的年份来推算。
	for _, action := range myActivity.FindAllStringSubmatch(text, -1) {
		year, _ := strconv.Atoi(action[1] + action[2])
		if year < birthYear && !strings.ContainsAny(action[3], unclearSubject) {
			c.Concern = beforeBirth
			return c
		}
	}
	for _, age := range myAge.FindAllStringSubmatch(text, -1) {
		// 只把直接相连的“某年我几岁”“我某年几岁”对应起来。
		a, _ := strconv.Atoi(age[4])
		year, _ := strconv.Atoi(age[1] + age[2])
		if age[3] == "今年" || age[3] == "现在" {
			year = currentYear
		}
		// 给虚岁、生日未到和记忆中的约数留出余量。
		diff := year - birthYear - a
		if a > 130 {
			c.Concern = "年龄可能没听清"
		} else if birthYear != 0 && year != 0 && (diff > 8 || diff < -8) {
			c.Concern = "年龄和出生年份对不上"
		}
	}
	return c
}
